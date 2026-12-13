package conformance

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// The cases of warm workspaces. Each sends setups without a repository, so a
// runner builds a warm workspace from its setup alone.

// startWarm starts the runner, and skips the case unless its hello says
// warm_workspaces: "The control plane sets a run's `warm` only for such a
// runner."
func (c *check) startWarm() {
	c.Helper()
	c.start()
	hellos := func() []received { return c.plane.messages(func(m received) bool { return m.Hello != nil }) }
	c.plane.await("say hello", func() bool { return len(hellos()) > 0 })
	if !hellos()[0].Hello.WarmWorkspaces {
		c.Skip("the runner keeps no warm workspaces")
	}
}

// complete gives the runner run and waits for its completion.
func (c *check) complete(run runnerv1.RunRequest) runnerv1.Completion {
	c.Helper()
	c.plane.give(run)
	return *c.completion(run.RunID).Completion
}

// expect checks that a run succeeded and started as want says.
func (c *check) expect(what string, completion runnerv1.Completion, want runnerv1.WarmOutcome) {
	c.Helper()
	if completion.State != "succeeded" || completion.Warm != want {
		c.Errorf("%s completed in state %q with warm %q (failed step %q: %s), want succeeded and %q", what, completion.State, completion.Warm, completion.FailedStep, completion.Error, want)
	}
}

// warmRun is a run of steps with no repository that starts from the warm
// workspace setup leaves under key.
func warmRun(key, setup string, steps ...runnerv1.Step) runnerv1.RunRequest {
	run := newRun(steps...)
	run.Repository = ""
	run.Warm = &runnerv1.Warm{Key: key, Run: setup}
	return run
}

func newWarmKey() string {
	random := make([]byte, 32)
	_, _ = rand.Read(random)
	return hex.EncodeToString(random)
}

// countSetup counts its builds in the home and leaves ready in the
// workspace.
const countSetup = `echo 1 >> "$HOME/count"; touch ready`

// "A run with `warm` starts from a copy of the warm workspace for `key`",
// "A runner that keeps none for `key` builds one first." and "A run's
// changes never reach the warm workspace." The second run removes what the
// setup left, and the third still finds it as the only build made it.
func warmStarts(c *check) {
	c.startWarm()
	key := newWarmKey()
	sawOneBuild := step("use", `test -f ready && test "$(cat "$HOME/count")" = 1`)
	c.expect("the first run", c.complete(warmRun(key, countSetup, sawOneBuild)), runnerv1.WarmBuilt)
	c.expect("the second run", c.complete(warmRun(key, countSetup, sawOneBuild, step("change", `rm ready && echo 2 >> "$HOME/count"`))), runnerv1.WarmHit)
	c.expect("the third run", c.complete(warmRun(key, countSetup, sawOneBuild)), runnerv1.WarmHit)
}

// "A new key builds a new one."
func newWarmKeyBuilds(c *check) {
	c.startWarm()
	sawOneBuild := step("use", `test -f ready && test "$(cat "$HOME/count")" = 1`)
	c.expect("a run with the first key", c.complete(warmRun(newWarmKey(), countSetup, sawOneBuild)), runnerv1.WarmBuilt)
	c.expect("a run with a new key", c.complete(warmRun(newWarmKey(), countSetup, sawOneBuild)), runnerv1.WarmBuilt)
}

// "A setup that fails leaves the run to start empty and report `cold`, never
// to fail."
func failingSetup(c *check) {
	c.startWarm()
	run := warmRun(newWarmKey(), "touch ready; echo setup broke >&2; exit 3", step("empty", `test -z "$(ls -A)"`), step("after", "true"))
	c.expect("a run whose setup fails", c.complete(run), runnerv1.WarmCold)
}

// "The setup runs with none of the run's secrets: no forge token and none of
// the variables the runner passes to steps." The run's own step sees the
// variable, so the setup would have had it to give.
func setupWithoutSecrets(c *check) {
	if c.secret == "" {
		c.Skip("conformance.Options.SecretVariable names no variable the runner passes to steps")
	}
	c.startWarm()
	setup := fmt.Sprintf(`printf '%%s' "${%s:-unset}" > seen`, c.secret)
	use := step("use", fmt.Sprintf(`test "$(cat seen)" = unset && test -n "${%s:-}"`, c.secret))
	c.expect("a run whose setup printed the secret", c.complete(warmRun(newWarmKey(), setup, use)), runnerv1.WarmBuilt)
}
