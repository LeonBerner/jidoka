package rexrunner

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sync"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/runner"
)

const (
	exchangePrefix = ".jidoka-rex-"
	requestFile    = "request.json"
	resultFile     = "result.json"
	eventsFolder   = "events"
	aliveFile      = "alive"
	fetchedFile    = "fetched"

	publishInterval  = time.Second
	listenInterval   = 5 * time.Second
	maxHandoverBytes = 64 << 10
)

func exchangeName(runID string) string { return exchangePrefix + runID }

func eventsPart(number int) string {
	return path.Join(eventsFolder, fmt.Sprintf("%06d.jsonl", number))
}

// The runner types a Handover into the tab, because Rex saves arguments and environments.
type Handover struct {
	Key    runner.ResultKey `json:"key"`
	Tokens runner.Tokens    `json:"tokens"`
	// Sockets are those of the Rex server, which no step may reach.
	Sockets []string `json:"sockets"`
	// Silence is after how long without the runner the host stops the steps.
	Silence time.Duration `json:"silence"`
}

func (h Handover) line() ([]byte, error) {
	body, err := json.Marshal(h)
	if err != nil {
		return nil, err
	}
	line := append(base64.StdEncoding.AppendEncode(nil, body), '\n')
	if len(line) > maxHandoverBytes {
		return nil, errors.New("the tokens of the run are too long to hand over")
	}
	return line, nil
}

func readLine(in io.Reader, limit int) ([]byte, error) {
	var line []byte
	one := make([]byte, 1)
	for len(line) < limit {
		read, err := in.Read(one)
		if read == 1 {
			if one[0] == '\n' || one[0] == '\r' {
				return line, nil
			}
			line = append(line, one[0])
		}
		if err != nil {
			return nil, err
		}
	}
	return nil, errors.New("the line is too long")
}

func ReadHandover(in io.Reader) (Handover, error) {
	line, err := readLine(in, maxHandoverBytes)
	if err != nil {
		return Handover{}, fmt.Errorf("read the handover: %w", err)
	}
	body, err := base64.StdEncoding.AppendDecode(nil, line)
	if err != nil {
		return Handover{}, errors.New("read the handover: it is not valid")
	}
	var handover Handover
	if err := json.Unmarshal(body, &handover); err != nil || len(handover.Key) == 0 || len(handover.Sockets) == 0 || handover.Silence <= 0 {
		return Handover{}, errors.New("read the handover: it is not valid")
	}
	return handover, nil
}

func (h Handover) into(request runnerv1.RunRequest) (runnerv1.RunRequest, error) {
	if len(h.Tokens.Read) != len(request.Read) {
		return request, fmt.Errorf("the handover has %d tokens for the %d repositories that the run can read", len(h.Tokens.Read), len(request.Read))
	}
	request = request.WithoutTokens()
	request.ForgeToken, request.AgentToken = h.Tokens.Forge, h.Tokens.Agent
	for index := range request.Read {
		request.Read[index].Token = h.Tokens.Read[index]
	}
	return request, nil
}

type Exchange struct {
	directory string
	runID     string
}

func OpenExchange(home, runID string) (Exchange, error) {
	if !runnerv1.ValidRunID(runID) {
		return Exchange{}, fmt.Errorf("invalid run ID %q", runID)
	}
	return Exchange{directory: filepath.Join(home, exchangeName(runID)), runID: runID}, nil
}

func (e Exchange) Create() error {
	if err := os.Mkdir(e.directory, 0o700); err != nil {
		return err
	}
	return os.Mkdir(filepath.Join(e.directory, eventsFolder), 0o700)
}

func (e Exchange) DataDirectory() string { return filepath.Join(e.directory, "data") }

func (e Exchange) Request(handover Handover) (runnerv1.RunRequest, error) {
	request, err := runner.ReadRequest(filepath.Join(e.directory, requestFile))
	if err != nil {
		return request, err
	}
	if request.RunID != e.runID {
		return request, errors.New("the request is for another run")
	}
	return handover.into(request)
}

func (e Exchange) WriteResult(key runner.ResultKey, result runner.RunResult) error {
	return runner.WriteResult(filepath.Join(e.directory, resultFile), key, result)
}

func (e Exchange) Remove() error { return runner.RemoveAll(e.directory) }

func (e Exchange) Follow(watch io.Writer) (stop func()) {
	parts := &publisher{directory: e.directory}
	ctx, cancel := context.WithCancel(context.Background())
	var ticking sync.WaitGroup
	ticking.Go(func() {
		ticker := time.NewTicker(publishInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				parts.publish()
			}
		}
	})
	events := filepath.Join(e.DataDirectory(), "runs", e.runID, "events.jsonl")
	stopTail := runner.TailLines(func() (*os.File, error) { return os.Open(events) }, io.MultiWriter(parts, watch))
	return func() {
		stopTail()
		cancel()
		ticking.Wait()
		parts.publish()
	}
}

type publisher struct {
	directory string
	mu        sync.Mutex
	waiting   bytes.Buffer
	published int
}

func (p *publisher) Write(lines []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.waiting.Write(lines)
}

func (p *publisher) publish() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.waiting.Len() == 0 {
		return
	}
	target := filepath.Join(p.directory, eventsPart(p.published+1))
	temporary := target + ".tmp"
	if os.WriteFile(temporary, p.waiting.Bytes(), 0o600) != nil || os.Rename(temporary, target) != nil {
		_ = os.Remove(temporary)
		return
	}
	p.published++
	p.waiting.Reset()
}

// AwaitHandover leaves its read of in behind when it gives up, so the caller must then exit.
func AwaitHandover(ctx context.Context, in io.Reader, timeout time.Duration) (Handover, error) {
	type answer struct {
		handover Handover
		err      error
	}
	answers := make(chan answer, 1)
	go func() {
		handover, err := ReadHandover(in)
		answers <- answer{handover, err}
	}()
	select {
	case found := <-answers:
		return found.handover, found.err
	case <-ctx.Done():
		return Handover{}, ctx.Err()
	case <-time.After(timeout):
		return Handover{}, errors.New("the runner sent no handover")
	}
}

var errSilent = errors.New("the host heard nothing from the runner, so it stopped the run")

// WhileHeard gives a context that ends when the runner is silent, and must be stopped.
func (e Exchange) WhileHeard(ctx context.Context, silence time.Duration) (context.Context, func()) {
	ctx, cancel := context.WithCancelCause(ctx)
	go func() {
		last, heard := "", wallNow()
		for pause(ctx, min(listenInterval, silence/10)) {
			said, _ := os.ReadFile(filepath.Join(e.directory, aliveFile))
			if string(said) != last {
				last, heard = string(said), wallNow()
			}
			if wallNow().Sub(heard) > silence {
				cancel(errSilent)
				return
			}
		}
	}()
	return ctx, func() { cancel(nil) }
}

// AwaitFetched reports whether the runner has the result.
func (e Exchange) AwaitFetched(ctx context.Context, timeout time.Duration) bool {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	for {
		if _, err := os.Stat(filepath.Join(e.directory, fetchedFile)); err == nil {
			return true
		}
		if !pause(ctx, publishInterval/4) {
			return false
		}
	}
}
