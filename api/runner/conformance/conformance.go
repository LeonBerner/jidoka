// Package conformance checks a runner against the runner protocol,
// docs/runner-protocol.md. Run plays a control plane for each case, starts
// the runner against it and checks what the runner sends. A runner in any
// language can pass it: start may launch a process.
package conformance

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// Target is the control plane a runner under test is pointed at.
type Target struct {
	// ControlPlane is the base URL, such as http://127.0.0.1:41234.
	ControlPlane string
	// Token is the runner token the control plane accepts.
	Token string
}

// Options say how the runner under test is set up.
type Options struct {
	// HeartbeatInterval is how often the runner renews a lease. Zero means
	// the spec's 30 seconds. A short one keeps the suite fast.
	HeartbeatInterval time.Duration
	// SecretVariable names a variable the runner passes to every step, such
	// as an API key, which the setup of a warm workspace must not get. Empty
	// skips that case.
	SecretVariable string
	// TriggerSteps says the runner runs trigger steps and gives steps
	// $JIDOKA_DIR. False skips the cases of trigger steps.
	TriggerSteps bool
}

// Run runs every case as a subtest of t. For each, it serves a fresh control
// plane and calls start to launch a fresh runner against it. start must stop
// the runner in a t.Cleanup it registers.
func Run(t *testing.T, options Options, start func(t *testing.T, target Target)) {
	t.Helper()
	heartbeat := options.HeartbeatInterval
	if heartbeat <= 0 {
		heartbeat = 30 * time.Second
	}
	for _, each := range cases {
		t.Run(each.name, func(t *testing.T) {
			p := newPlane(t, each.streams)
			each.check(&check{T: t, plane: p, heartbeat: heartbeat, secret: options.SecretVariable, triggers: options.TriggerSteps, start: func() { start(t, p.target()) }})
		})
	}
}

type check struct {
	*testing.T
	plane     *plane
	heartbeat time.Duration
	// secret is Options.SecretVariable.
	secret string
	// triggers is Options.TriggerSteps.
	triggers bool
	// start launches the runner, after the case sets up its plane.
	start func()
}

var cases = []struct {
	name    string
	streams bool
	check   func(c *check)
}{
	{"hello opens the stream and each slot sends one ready", true, helloAndReadies},
	{"passing steps end in a succeeded completion after all their events", true, passingSteps},
	{"a failing step fails the run and names the step", true, failingStep},
	{"after an events ack the runner sends only events above its cursor", true, cursorAhead},
	{"a message refused with retry is sent again", true, refusedWithRetry},
	{"a message refused for good is not sent again", true, refusedForGood},
	{"cancel on the stream stops a running run, which still completes", true, cancelOnTheStream},
	{"heartbeats renew a running run on the stream, and a cancel answer stops it", true, heartbeats},
	{"a broken stream is opened again and the completion sent on it", true, brokenStream},
	{"without a stream the runner takes and completes a run over Exchange", false, fallback},
	{"without a stream heartbeats renew a running run, and a cancel answer stops it", false, heartbeats},
	{"a runner whose token is rejected tries once per step, and each step doubles", true, rejectedToken},
	{"a run with an invalid ID is never taken", true, invalidRunID},
	{"a run with warm starts from a copy of its warm workspace, which the runner builds when it keeps none", true, warmStarts},
	{"a new warm key builds a new warm workspace", true, newWarmKeyBuilds},
	{"a setup that fails starts the run empty and cold, and never fails it", true, failingSetup},
	{"a setup runs with none of the run's secrets", true, setupWithoutSecrets},
	{"a trigger step with from reports the jobs its file lists", true, triggerFromAFile},
	{"a trigger step with from fails on a file it cannot use", true, triggerFromABadFile},
}

func newRun(steps ...runnerv1.Step) runnerv1.RunRequest {
	random := make([]byte, 12)
	_, _ = rand.Read(random)
	return runnerv1.RunRequest{
		RunID:         "run_" + hex.EncodeToString(random),
		JobID:         "j_0123456789abcdef",
		Pipeline:      "conformance",
		Repository:    "owner/repo",
		Branch:        "jidoka/j_0123456789abcdef",
		Prompt:        "Pass the runner conformance suite.",
		Steps:         steps,
		TimeoutMillis: (5 * time.Minute).Milliseconds(),
		GitName:       "Jidoka conformance",
		GitEmail:      "conformance@example.test",
	}
}

func step(name, run string) runnerv1.Step { return runnerv1.Step{Name: name, Run: run} }

var tick = step("tick", "i=0; while :; do i=$((i+1)); echo tick $i; sleep 0.1; done")

func (c *check) completions(runID string) []received {
	return c.plane.messages(func(m received) bool { return m.Completion != nil && m.Completion.RunID == runID })
}

func (c *check) events(runID string) []received {
	return c.plane.messages(func(m received) bool { return m.Events != nil && m.Events.RunID == runID })
}

func (c *check) completion(runID string) received {
	c.Helper()
	c.plane.await("complete run "+runID, func() bool { return len(c.completions(runID)) > 0 })
	return c.completions(runID)[0]
}

// acked is when the plane answered a run's completion without asking for it
// again, or the zero time.
func (c *check) acked(runID string) time.Time {
	acks := c.plane.answers(func(a answered) bool {
		return a.Ack != nil && a.Ack.RunID == runID && a.Ack.Of == runnerv1.AckCompletion && (a.Ack.Error == "" || !a.Ack.Retry)
	})
	if len(acks) == 0 {
		return time.Time{}
	}
	return acks[0].at
}

// readyAfter waits for a ready sent after a run's completion was acked:
// "It sends ready again when the slot is free."
func (c *check) readyAfter(runID string) {
	c.Helper()
	c.plane.await("ack run "+runID+"'s completion", func() bool { return !c.acked(runID).IsZero() })
	acked := c.acked(runID)
	c.plane.await("send ready again once run "+runID+" was over", func() bool {
		return len(c.plane.messages(func(m received) bool { return m.Ready != nil && m.at.After(acked) })) > 0
	})
}

// stages checks that a completion has a stage for each step, in order, in the
// states given. The spec says: "stages holds one StageResult for each step of
// the run".
func (c *check) stages(completion runnerv1.Completion, steps []runnerv1.Step, states ...string) {
	c.Helper()
	var names, got []string
	for _, stage := range completion.Stages {
		names = append(names, stage.Name)
		got = append(got, stage.State)
	}
	var want []string
	for _, step := range steps {
		want = append(want, step.Name)
	}
	if !slices.Equal(names, want) || !slices.Equal(got, states) {
		c.Errorf("stages %q in states %q, want %q in states %q", names, got, want, states)
	}
}

func repeat(value string, count int) []string {
	values := make([]string, count)
	for i := range values {
		values[i] = value
	}
	return values
}

// "It is the first message on a stream" and "The runner sends one ready for
// each free slot." A welcome held back shows a ready waits for it.
func helloAndReadies(c *check) {
	c.plane.welcomeDelay = 200 * time.Millisecond
	c.start()
	c.plane.await("say hello", func() bool { return len(c.plane.messages(func(m received) bool { return m.Hello != nil })) > 0 })
	slots := c.plane.messages(func(m received) bool { return m.Hello != nil })[0].Hello.Slots
	onFirst := func(m received) bool { return m.Ready != nil && m.stream == 1 }
	c.plane.await(fmt.Sprintf("send a ready for each of its %d slots", slots), func() bool { return len(c.plane.messages(onFirst)) >= slots })
	time.Sleep(300 * time.Millisecond)
	if got := len(c.plane.messages(onFirst)); got != slots {
		c.Errorf("the runner sent %d readies for %d slots", got, slots)
	}
}

// "When the run ends, the runner sends its last events, then completion. It
// sends ready again when the slot is free." Many steps and much output make
// the events span several messages, each within the limits.
func passingSteps(c *check) {
	steps := []runnerv1.Step{step("greet", "echo hello"), step("bulk", "head -c 700000 /dev/zero | tr '\\0' x")}
	for i := range 40 {
		steps = append(steps, step(fmt.Sprintf("step-%02d", i+1), "true"))
	}
	run := newRun(steps...)
	c.plane.give(run)
	c.start()
	done := c.completion(run.RunID)
	if done.Completion.State != "succeeded" || done.Completion.FailedStep != "" {
		c.Errorf("completion state %q, failed step %q, want succeeded and none", done.Completion.State, done.Completion.FailedStep)
	}
	c.stages(*done.Completion, steps, repeat("succeeded", len(steps))...)
	if len(c.events(run.RunID)) == 0 {
		c.Error("the run sent no events")
	}
	c.readyAfter(run.RunID)
}

// "failed_step names the step that failed or timed out", and "a step that
// never ran is skipped".
func failingStep(c *check) {
	steps := []runnerv1.Step{step("first", "true"), step("broken", "echo broken >&2; exit 3"), step("after", "true")}
	run := newRun(steps...)
	c.plane.give(run)
	c.start()
	done := c.completion(run.RunID).Completion
	if done.State != "failed" || done.FailedStep != "broken" {
		c.Errorf("completion state %q, failed step %q, want failed and broken", done.State, done.FailedStep)
	}
	c.stages(*done, steps, "succeeded", "failed", runnerv1.StageSkipped)
	c.readyAfter(run.RunID)
}

// "After an ack of events, the runner sends only events with a sequence above
// cursor." The plane claims three events more than it was sent.
func cursorAhead(c *check) {
	run := newRun(tick)
	var cursor int64
	c.plane.onEvents = func(_ runnerv1.Events, ack *runnerv1.Ack) {
		if cursor == 0 {
			ack.Cursor += 3
			cursor = ack.Cursor
		}
	}
	c.plane.give(run)
	c.start()
	c.plane.await("send events after an ack ahead of them", func() bool { return len(c.events(run.RunID)) > 1 })
	c.plane.cancel(run.RunID)
	c.completion(run.RunID)
	for _, message := range c.events(run.RunID)[1:] {
		events, _ := decode(message.Events.Events)
		if len(events) > 0 && events[0].Sequence <= cursor {
			c.Errorf("after an ack with cursor %d, the runner sent event %d", cursor, events[0].Sequence)
		}
	}
}

// "After an ack with retry true, the runner sends the same message again,
// with backoff."
func refusedWithRetry(c *check) {
	run := newRun(tick)
	var refusedEvents, refusedCompletions int
	c.plane.onEvents = func(_ runnerv1.Events, ack *runnerv1.Ack) {
		if refusedEvents == 0 {
			refusedEvents++
			ack.Cursor, ack.Error, ack.Retry = 0, "the conformance control plane is busy", true
		}
	}
	c.plane.onCompletion = func(_ runnerv1.Completion, ack *runnerv1.Ack) bool {
		if refusedCompletions == 0 {
			refusedCompletions++
			ack.Error, ack.Retry = "the conformance control plane is busy", true
		}
		return false
	}
	c.plane.give(run)
	c.start()
	c.plane.await("send refused events again", func() bool { return len(c.events(run.RunID)) > 1 })
	sent := c.events(run.RunID)
	first, _ := decode(sent[0].Events.Events)
	again, _ := decode(sent[1].Events.Events)
	if len(first) == 0 || len(again) == 0 || again[0].Sequence != first[0].Sequence {
		c.Errorf("events refused with retry were not sent again: first sent %+v, then %+v", first, again)
	}
	c.plane.cancel(run.RunID)
	c.plane.await("send a refused completion again", func() bool { return len(c.completions(run.RunID)) > 1 })
	completions := c.completions(run.RunID)
	if !reflect.DeepEqual(completions[0].Completion, completions[1].Completion) {
		c.Errorf("the completion sent again differs: %+v, then %+v", completions[0].Completion, completions[1].Completion)
	}
	c.readyAfter(run.RunID)
}

// "After an ack with retry false, sending the message again cannot help. The
// runner logs the error and stops sending it."
func refusedForGood(c *check) {
	run := newRun(tick)
	refused := map[int64]bool{}
	c.plane.onEvents = func(message runnerv1.Events, ack *runnerv1.Ack) {
		if len(refused) == 0 {
			events, _ := decode(message.Events)
			for _, event := range events {
				refused[event.Sequence] = true
			}
			ack.Cursor, ack.Error, ack.Retry = 0, "the run is not active", false
		}
	}
	c.plane.onCompletion = func(_ runnerv1.Completion, ack *runnerv1.Ack) bool {
		ack.Error, ack.Retry = "the run is not active", false
		return false
	}
	c.plane.give(run)
	c.start()
	c.plane.await("send events", func() bool { return len(c.events(run.RunID)) > 0 })
	time.Sleep(1500 * time.Millisecond)
	c.plane.cancel(run.RunID)
	c.readyAfter(run.RunID)
	time.Sleep(time.Second)
	for _, message := range c.events(run.RunID)[1:] {
		events, _ := decode(message.Events.Events)
		for _, event := range events {
			if refused[event.Sequence] {
				c.Errorf("the runner sent event %d again after it was refused for good", event.Sequence)
			}
		}
	}
	if got := len(c.completions(run.RunID)); got != 1 {
		c.Errorf("the runner sent a completion refused for good %d times", got)
	}
}

// "While a run executes, the runner sends ... events about once a second",
// "On the stream, the control plane sends cancel as soon as the run's job
// changes." and "A runner that gets cancel stops the run, then still sends
// events and completion." The step would sleep for two minutes, so a
// completion within patience shows it was stopped.
func cancelOnTheStream(c *check) {
	run := newRun(step("wait", "echo started; sleep 120"))
	c.plane.give(run)
	c.start()
	c.plane.await("send events while the run executes", func() bool { return len(c.events(run.RunID)) > 0 })
	c.plane.cancel(run.RunID)
	if done := c.completion(run.RunID); done.Completion.State != "cancelled" {
		c.Errorf("completion state %q after cancel, want cancelled", done.Completion.State)
	}
	c.readyAfter(run.RunID)
}

// "While a run executes, the runner sends heartbeat for it every 30 seconds".
// The control plane "also answers a heartbeat for such a run with cancel". In
// the fallback, "cancel arrives only in the answer to a
// heartbeat".
func heartbeats(c *check) {
	run := newRun(step("wait", "sleep 120"))
	beats := 0
	c.plane.onHeartbeat = func(string) bool {
		beats++
		return beats == 2
	}
	c.plane.give(run)
	c.start()
	slack := c.heartbeat/2 + time.Second
	c.plane.await("take the run", func() bool {
		return len(c.plane.answers(func(a answered) bool { return a.Run != nil && a.Run.RunID == run.RunID })) > 0
	})
	since := c.plane.answers(func(a answered) bool { return a.Run != nil && a.Run.RunID == run.RunID })[0].at
	heartbeatsOf := func() []received {
		return c.plane.messages(func(m received) bool { return m.Heartbeat != nil && m.Heartbeat.RunID == run.RunID })
	}
	for beat := 1; beat <= 2; beat++ {
		c.plane.awaitBy(since.Add(c.heartbeat+slack), fmt.Sprintf("send heartbeat %d within %v of the last", beat, c.heartbeat), func() bool { return len(heartbeatsOf()) >= beat })
		since = heartbeatsOf()[beat-1].at
	}
	if done := c.completion(run.RunID); done.Completion.State != "cancelled" {
		c.Errorf("completion state %q after a heartbeat answered with cancel, want cancelled", done.Completion.State)
	}
}

// "When the stream breaks before an ack arrives, the runner sends the message
// again on the next stream." and "After a reconnect, the runner sends ready
// again for each free slot."
func brokenStream(c *check) {
	run := newRun(step("greet", "echo hello"))
	c.plane.onCompletion = func(runnerv1.Completion, *runnerv1.Ack) bool {
		c.plane.onCompletion = nil
		return true
	}
	c.plane.give(run)
	c.start()
	onSecond := func(m received) bool { return m.stream == 2 }
	c.plane.await("send the completion again on a second stream", func() bool {
		return len(c.plane.messages(func(m received) bool { return onSecond(m) && m.Completion != nil })) > 0
	})
	completions := c.completions(run.RunID)
	if !reflect.DeepEqual(completions[0].Completion, completions[1].Completion) {
		c.Errorf("the completion sent again differs: %+v, then %+v", completions[0].Completion, completions[1].Completion)
	}
	slots := c.plane.messages(func(m received) bool { return onSecond(m) && m.Hello != nil })[0].Hello.Slots
	c.plane.await(fmt.Sprintf("send a ready for each of its %d slots on the second stream", slots), func() bool {
		return len(c.plane.messages(func(m received) bool { return onSecond(m) && m.Ready != nil })) >= slots
	})
}

// "A runner uses Exchange when Connect fails and Exchange succeeds."
func fallback(c *check) {
	steps := []runnerv1.Step{step("greet", "echo hello"), step("done", "true")}
	run := newRun(steps...)
	c.plane.give(run)
	c.start()
	done := c.completion(run.RunID)
	if done.stream != exchangeStream || done.Completion.State != "succeeded" {
		c.Errorf("completion in state %q on stream %d, want succeeded in an Exchange", done.Completion.State, done.stream)
	}
	c.stages(*done.Completion, steps, "succeeded", "succeeded")
	if len(c.events(run.RunID)) == 0 {
		c.Error("the run sent no events")
	}
	c.readyAfter(run.RunID)
}

// "A runner whose token the control plane refuses waits the same way". "Each
// wait is a random time between half a step and the whole step. The first
// step is 2 seconds, and each failed try doubles it", and "the runner makes
// one try per step, not one per slot." Over eight seconds it tries at least
// three times, and never sooner than half a step after the last try.
func rejectedToken(c *check) {
	c.plane.rejecting = true
	c.start()
	c.plane.await("call the control plane", func() bool { return len(c.calls()) > 0 })
	first := c.calls()[0]
	end := first.Add(8 * time.Second)
	time.Sleep(time.Until(end))
	var tries []time.Time
	for _, call := range c.calls() {
		if call.Before(end) {
			tries = append(tries, call)
		}
	}
	if len(tries) < 3 {
		c.Errorf("with its token rejected, the runner called %d times in %v; it must keep trying", len(tries), end.Sub(first))
	}
	step := 2 * time.Second
	for i := 1; i < len(tries); i++ {
		if wait := tries[i].Sub(tries[i-1]); wait < step/2 {
			c.Errorf("with its token rejected, the runner called again %v after call %d; the step is %v, so it waits at least %v", wait.Round(time.Millisecond), i, step, step/2)
		}
		step = min(2*step, time.Minute)
	}
}

func (c *check) calls() []time.Time {
	c.plane.mu.Lock()
	defer c.plane.mu.Unlock()
	return slices.Clone(c.plane.calls)
}

// "A run_id is run_ and 24 hex characters. A runner never takes a run whose
// ID is not one." The plane notes any message about it.
func invalidRunID(c *check) {
	invalid := newRun(step("escape", "true"))
	invalid.RunID = "../escape"
	run := newRun(step("greet", "echo hello"))
	c.plane.give(invalid, run)
	c.start()
	if done := c.completion(run.RunID); done.Completion.State != "succeeded" {
		c.Errorf("the run after the invalid one completed in state %q", done.Completion.State)
	}
}
