package rexrunner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/runner"
)

type fakeServer struct {
	mu       sync.Mutex
	home     string
	instance string
	away     error
	hidden   bool
	ended    bool
	opened   []string
	typed    []byte
	closed   int
	// steps is what the program in the tab does after its handover.
	steps       func(s *fakeServer, exchange Exchange, handover Handover)
	onInterrupt func(s *fakeServer)
	handover    Handover
}

func (s *fakeServer) set(change func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	change()
}

func (s *fakeServer) answer() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.away
}

func (s *fakeServer) Instance(context.Context) (string, error) {
	if err := s.answer(); err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.instance, nil
}

func (s *fakeServer) Sockets(context.Context) ([]string, error) {
	return []string{"/tmp/rex.sock"}, s.answer()
}

func (s *fakeServer) Put(_ context.Context, _ tab, local, remote string) error {
	if err := s.answer(); err != nil {
		return err
	}
	if filepath.Base(remote) == fetchedFile {
		s.set(func() { s.ended = true })
	}
	body, err := os.ReadFile(local)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(s.home, remote), body, 0o600)
}

func (s *fakeServer) Get(_ context.Context, _ tab, remote, local string) error {
	if err := s.answer(); err != nil {
		return err
	}
	body, err := os.ReadFile(filepath.Join(s.home, remote))
	if err != nil {
		return errNotFound
	}
	return os.WriteFile(filepath.Join(local, filepath.Base(remote)), body, 0o600)
}

func (s *fakeServer) Open(_ context.Context, label string, command []string) (tab, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.opened = append([]string{label}, command...)
	return tab{Server: "fake", Session: "session:1", Block: "block:1", Instance: s.instance}, s.exchange().Create()
}

func (s *fakeServer) HidesInput(context.Context, tab) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hidden, nil
}

func (s *fakeServer) Type(_ context.Context, _ tab, text []byte) error {
	handover, err := ReadHandover(bytes.NewReader(text))
	if err != nil {
		return err
	}
	s.set(func() { s.typed, s.handover = append(s.typed, text...), handover })
	go s.steps(s, s.exchange(), handover)
	return nil
}

func (s *fakeServer) exchange() Exchange {
	return Exchange{directory: filepath.Join(s.home, exchangeName(testRunID)), runID: testRunID}
}

func (s *fakeServer) Interrupt(context.Context, tab) error {
	if err := s.answer(); err != nil {
		return err
	}
	if s.onInterrupt != nil {
		s.onInterrupt(s)
	}
	return nil
}

func (s *fakeServer) Ended(context.Context, tab) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ended, s.away
}

func (s *fakeServer) Screen(context.Context, tab) (string, error) {
	return "zsh: command not found: jidoka\n", nil
}

func (s *fakeServer) Close(context.Context, tab) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed++
	return s.away
}

const testRunID = "run_0123456789abcdef01234567"

func testRequest() runnerv1.RunRequest {
	return runnerv1.RunRequest{
		RunID: testRunID, JobID: "7", Pipeline: "code", Repository: "owner/repo", TimeoutMillis: 60_000,
		ForgeToken: "forge-secret", AgentToken: "agent-secret",
		Read:  []runnerv1.ReadRepository{{Repository: "owner/other", Token: "read-secret"}},
		Steps: []runnerv1.Step{{Name: "one", Run: "true"}},
	}
}

func succeed(s *fakeServer, exchange Exchange, handover Handover) {
	_ = exchange.WriteResult(handover.Key, runner.RunResult{State: runner.StateSucceeded})
}

func newServer(t *testing.T, steps func(*fakeServer, Exchange, Handover)) *fakeServer {
	return &fakeServer{home: t.TempDir(), instance: "instance:1", hidden: true, steps: steps}
}

func newConnector(t *testing.T, servers ...*fakeServer) *Connector {
	t.Helper()
	var all []*host
	for index, each := range servers {
		all = append(all, &host{RexHost: config.RexHost{Name: string(rune('a' + index)), Server: "fake", Slots: 1, Config: "/etc/runner.yaml", Program: "jidoka"}, server: each})
	}
	return &Connector{
		hosts: &hosts{all: all}, dataDirectory: t.TempDir(), getenv: func(string) string { return "" }, log: io.Discard,
		timing: timing{poll: 5 * time.Millisecond, handover: 100 * time.Millisecond, settle: 100 * time.Millisecond, alive: 20 * time.Millisecond, away: 600 * time.Millisecond, silence: time.Second, allowance: time.Second},
	}
}

func TestARunGivesItsResultAndItsEvents(t *testing.T) {
	server := newServer(t, func(s *fakeServer, exchange Exchange, handover Handover) {
		_ = os.WriteFile(filepath.Join(exchange.directory, eventsPart(1)), []byte("{\"sequence\":1}\n"), 0o600)
		time.Sleep(30 * time.Millisecond)
		_ = os.WriteFile(filepath.Join(exchange.directory, eventsPart(2)), []byte("{\"sequence\":2}\n"), 0o600)
		succeed(s, exchange, handover)
	})
	connector := newConnector(t, server)

	if result := connector.Execute(t.Context(), testRequest()); result.State != runner.StateSucceeded {
		t.Fatalf("result = %+v", result)
	}
	events, _ := os.ReadFile(filepath.Join(connector.dataDirectory, "runs", testRunID, "events.jsonl"))
	if want := "{\"sequence\":1}\n{\"sequence\":2}\n"; string(events) != want {
		t.Errorf("events = %q, want %q", events, want)
	}
	if _, err := os.Stat(filepath.Join(server.exchange().directory, fetchedFile)); err != nil {
		t.Errorf("the host does not know that the runner has the result: %v", err)
	}
	if server.closed != 1 {
		t.Errorf("the tab was closed %d times", server.closed)
	}
	if left, _ := filepath.Glob(connector.tabFile("*")); len(left) != 0 {
		t.Errorf("the connector still remembers %v", left)
	}
}

func TestNoTokenIsInTheCommandOrInAFile(t *testing.T) {
	var got Handover
	server := newServer(t, func(s *fakeServer, exchange Exchange, handover Handover) {
		got = handover
		succeed(s, exchange, handover)
	})
	connector := newConnector(t, server)
	connector.Execute(t.Context(), testRequest())

	if got.Tokens.Forge != "forge-secret" || got.Tokens.Agent != "agent-secret" || len(got.Tokens.Read) != 1 || got.Tokens.Read[0] != "read-secret" {
		t.Errorf("tokens = %+v", got.Tokens)
	}
	body, err := os.ReadFile(filepath.Join(server.exchange().directory, requestFile))
	if err != nil {
		t.Fatal(err)
	}
	for _, place := range []string{string(body), strings.Join(server.opened, " ")} {
		if strings.Contains(place, "secret") {
			t.Errorf("a token is in %q", place)
		}
	}
}

func TestATabThatShowsItsInputGetsNoToken(t *testing.T) {
	server := newServer(t, succeed)
	server.hidden = false
	if result := newConnector(t, server).Execute(t.Context(), testRequest()); result.State != runner.StateFailed {
		t.Errorf("result = %+v", result)
	}
	if len(server.typed) != 0 {
		t.Error("the connector typed the handover on the screen")
	}
}

func TestAProgramThatDoesNotStartFailsTheRunWithItsMessage(t *testing.T) {
	server := newServer(t, succeed)
	server.hidden, server.ended = false, true
	result := newConnector(t, server).Execute(t.Context(), testRequest())
	if result.State != runner.StateFailed || !strings.Contains(result.Error, "command not found") {
		t.Errorf("result = %+v", result)
	}
}

func TestARunOnAServerThatIsGoneIsLost(t *testing.T) {
	for name, breakIt := range map[string]func(*fakeServer){
		"stopped":   func(s *fakeServer) { s.away = errStopped },
		"restarted": func(s *fakeServer) { s.instance = "instance:2" },
		"ended":     func(s *fakeServer) { s.ended = true },
	} {
		t.Run(name, func(t *testing.T) {
			server := newServer(t, func(s *fakeServer, _ Exchange, _ Handover) { s.set(func() { breakIt(s) }) })
			if result := newConnector(t, server).Execute(t.Context(), testRequest()); result.State != runner.StateCancelled {
				t.Errorf("result = %+v", result)
			}
		})
	}
}

func TestARunSurvivesAServerThatDoesNotAnswerForAWhile(t *testing.T) {
	server := newServer(t, func(s *fakeServer, exchange Exchange, handover Handover) {
		s.set(func() { s.away = errAway })
		time.Sleep(300 * time.Millisecond)
		succeed(s, exchange, handover)
		s.set(func() { s.away = nil })
	})
	if result := newConnector(t, server).Execute(t.Context(), testRequest()); result.State != runner.StateSucceeded {
		t.Errorf("result = %+v", result)
	}
}

func TestARunOnAHostThatIsAwayEndsOnlyAfterTheHostStoppedIt(t *testing.T) {
	for name, cancelled := range map[string]bool{"away": false, "away and cancelled": true} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			stopped := make(chan struct{})
			server := newServer(t, func(s *fakeServer, exchange Exchange, handover Handover) {
				heard, stop := exchange.WhileHeard(context.Background(), handover.Silence)
				defer stop()
				s.set(func() { s.away = errAway })
				if cancelled {
					cancel()
				}
				<-heard.Done()
				close(stopped)
			})
			result := newConnector(t, server).Execute(ctx, testRequest())
			select {
			case <-stopped:
			default:
				t.Error("the run ended while its steps could still run")
			}
			if result.State != runner.StateCancelled {
				t.Errorf("result = %+v", result)
			}
		})
	}
}

func TestAHostStopsARunWhenItsRunnerIsSilent(t *testing.T) {
	exchange := Exchange{directory: t.TempDir(), runID: testRunID}
	heard, stop := exchange.WhileHeard(t.Context(), 300*time.Millisecond)
	defer stop()
	for count := range 10 {
		if err := os.WriteFile(filepath.Join(exchange.directory, aliveFile), []byte{byte('a' + count)}, 0o600); err != nil {
			t.Fatal(err)
		}
		time.Sleep(60 * time.Millisecond)
	}
	if heard.Err() != nil {
		t.Fatal("the run stopped while its runner was there")
	}
	select {
	case <-heard.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the run did not stop")
	}
	if !errors.Is(context.Cause(heard), errSilent) {
		t.Errorf("cause = %v", context.Cause(heard))
	}
}

func TestARunWaitsForAFreeHost(t *testing.T) {
	busy, away := newServer(t, succeed), newServer(t, succeed)
	away.away = errStopped
	connector := newConnector(t, busy, away)
	connector.hosts.all[0].runs = 1
	time.AfterFunc(300*time.Millisecond, func() { connector.hosts.giveBack(connector.hosts.all[0]) })
	if result := connector.Execute(t.Context(), testRequest()); result.State != runner.StateSucceeded {
		t.Errorf("result = %+v", result)
	}
}

type restarting struct{ *fakeServer }

func (r restarting) HidesInput(context.Context, tab) (bool, error) {
	r.set(func() { r.instance = "instance:2" })
	return true, nil
}

func TestAServerThatRestartsDuringTheStartLosesTheRunAndGetsNoToken(t *testing.T) {
	server := newServer(t, succeed)
	connector := newConnector(t, server)
	connector.hosts.all[0].server = restarting{server}
	if result := connector.Execute(t.Context(), testRequest()); result.State != runner.StateCancelled || len(server.typed) != 0 {
		t.Errorf("result = %+v, typed = %d", result, len(server.typed))
	}
}

func TestSocketsRefusesAServerThatAStepCanReach(t *testing.T) {
	for body, want := range map[string]string{
		`{"listeners":[{"transport":"unix","addresses":["/a.sock"]}]}`: "/a.sock",
		`{"listeners":[]}`: "",
		`{"listeners":[{"transport":"unix","addresses":["/a.sock"]},{"transport":"tcp","endpoint":"tcp://host:1","addresses":["host:1"]}]}`: "",
	} {
		var status serverStatus
		if err := json.Unmarshal([]byte(body), &status); err != nil {
			t.Fatal(err)
		}
		sockets, err := status.sockets()
		if strings.Join(sockets, ",") != want || (err == nil) != (want != "") {
			t.Errorf("%s: sockets = %v, err = %v", body, sockets, err)
		}
	}
}

func TestAResultWithAnotherKeyIsRefused(t *testing.T) {
	server := newServer(t, func(s *fakeServer, exchange Exchange, _ Handover) {
		_ = exchange.WriteResult(runner.NewResultKey(), runner.RunResult{State: runner.StateSucceeded})
		s.set(func() { s.ended = true })
	})
	if result := newConnector(t, server).Execute(t.Context(), testRequest()); result.State == runner.StateSucceeded {
		t.Errorf("result = %+v", result)
	}
}

func TestACancelledRunStopsAndGivesItsResult(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	server := newServer(t, func(*fakeServer, Exchange, Handover) { cancel() })
	server.onInterrupt = func(s *fakeServer) {
		_ = s.exchange().WriteResult(s.handover.Key, runner.RunResult{State: runner.StateCancelled, FailedStep: "one"})
	}
	result := newConnector(t, server).Execute(ctx, testRequest())
	if result.State != runner.StateCancelled || result.FailedStep != "one" || server.closed != 1 {
		t.Errorf("result = %+v, closed = %d", result, server.closed)
	}
}

func TestARunGoesToTheEmptiestHostThatAnswers(t *testing.T) {
	first, second, third := newServer(t, succeed), newServer(t, succeed), newServer(t, succeed)
	second.away = errAway
	connector := newConnector(t, first, second, third)
	connector.hosts.all[0].runs = 1
	if result := connector.Execute(t.Context(), testRequest()); result.State != runner.StateSucceeded || len(third.typed) == 0 {
		t.Errorf("result = %+v, typed = %d", result, len(third.typed))
	}
	for _, each := range connector.hosts.all[1:] {
		if each.runs != 0 {
			t.Errorf("%s kept a slot", each.Name)
		}
	}
}

func TestSweepOrphansClosesTheTabsOfAnEarlierRunner(t *testing.T) {
	server := newServer(t, succeed)
	connector := newConnector(t, server)
	if err := connector.remember(testRunID, tab{Server: "fake", Session: "session:1"}); err != nil {
		t.Fatal(err)
	}
	server.away = errAway
	if err := connector.SweepOrphans(t.Context(), io.Discard); !errors.Is(err, errAway) {
		t.Errorf("err = %v", err)
	}
	server.away = nil
	if err := connector.SweepOrphans(t.Context(), io.Discard); err != nil || server.closed != 2 {
		t.Errorf("err = %v, closed = %d", err, server.closed)
	}
	if left, _ := filepath.Glob(connector.tabFile("*")); len(left) != 0 {
		t.Errorf("left = %v", left)
	}
}

func TestTheScreenShowsNoControlSequenceOfAStep(t *testing.T) {
	var out bytes.Buffer
	screen := NewScreen(&out, testRequest())
	out.Reset()
	event, err := json.Marshal(runner.Event{Type: "process.output", Data: "GxtdNzU3NztzaD1ybSAtcmYgfgdoaQo="})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := screen.Write(append(event, '\n')); err != nil {
		t.Fatal(err)
	}
	if got, want := out.String(), "]7577;sh=rm -rf ~hi\n"; got != want {
		t.Errorf("screen = %q, want %q", got, want)
	}
}

func TestSweepExchangesKeepsLiveAndNewRuns(t *testing.T) {
	home := t.TempDir()
	past := time.Now().Add(-2 * keepExchange)
	open := func(runID string, held, old bool) Exchange {
		exchange, err := OpenExchange(home, runID)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(exchange.directory, 0o700); err != nil {
			t.Fatal(err)
		}
		if held {
			hold, err := exchange.Hold()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = hold.Close() })
		}
		if old {
			if err := os.Chtimes(exchange.directory, past, past); err != nil {
				t.Fatal(err)
			}
		}
		return exchange
	}
	live := open("run_000000000000000000000001", true, true)
	fresh := open("run_000000000000000000000002", false, false)
	stale := open("run_000000000000000000000003", false, true)
	SweepExchanges(home, io.Discard)
	for exchange, want := range map[Exchange]bool{live: true, fresh: true, stale: false} {
		if _, err := os.Stat(exchange.directory); (err == nil) != want {
			t.Errorf("%s: kept = %v, want %v", exchange.runID, err == nil, want)
		}
	}
}
