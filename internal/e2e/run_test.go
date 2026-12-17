// Package e2e proves the whole run path with fake claude and gh commands and a local Git remote.
package e2e

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/agentrunner"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/fakegh"
	"github.com/LeonBerner/jidoka/internal/identity"
	"github.com/LeonBerner/jidoka/internal/insights"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
	"github.com/LeonBerner/jidoka/internal/ship"
)

type system struct {
	db     *database.DB
	store  *jobstore.Store
	runs   *runstore.Store
	people *identity.Store
	remote string
	output string
	data   string
	github *fakegh.GitHub
	log    *lockedBuffer
	// runnerLog is what the local runner logged.
	runnerLog *lockedBuffer
	// address is where the control plane listens.
	address string
	// replicas are the API processes behind address, when apiReplicasEnv runs
	// more than one process.
	replicas []string
	// restart stops the control plane and starts a new one on the same database.
	restart func(t *testing.T)
	token   string
}

// lockedBuffer collects a log while the control plane or the runner writes
// it.
type lockedBuffer struct {
	mu     sync.Mutex
	buffer bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.String()
}

// options changes what start builds.
type options struct {
	// claude is the fake claude command that the shipped pipelines run.
	claude func(output string) string
	// factory, when set, adds files to the factory before it is loaded.
	factory func(t *testing.T, directory string)
	// github is added to the github section of config.yaml.
	github string
	// config is added to the end of config.yaml.
	config string
	// repositories, when set, replaces github.repositories, [owner/repo].
	repositories string
	// slots is how many runs the runner takes at once, one when unset.
	slots int
	// warm has the runner keep warm workspaces.
	warm bool
	// runner, when set, replaces the env line of runner.yaml.
	runner string
}

func git(t *testing.T, directory string, args ...string) string {
	t.Helper()
	command := exec.Command("git", args...)
	command.Dir = directory
	command.Env = append(os.Environ(), "GIT_AUTHOR_NAME=F", "GIT_AUTHOR_EMAIL=f@example.test", "GIT_COMMITTER_NAME=F", "GIT_COMMITTER_EMAIL=f@example.test")
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, output)
	}
	return strings.TrimSpace(string(output))
}

func writeFile(t *testing.T, path, body string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
}

func newRemote(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	remote := filepath.Join(root, "origin.git")
	git(t, root, "init", "--quiet", "--bare", "--initial-branch=main", remote)
	seed := filepath.Join(root, "seed")
	git(t, root, "init", "--quiet", "--initial-branch=main", seed)
	git(t, seed, "commit", "--quiet", "--allow-empty", "-m", "init")
	git(t, seed, "push", "--quiet", remote, "main")
	return remote
}

// fakeLaterSteps is what the fake claude does after the implement step: the
// review writes the verdict in the output directory's verdict file, or
// accepted, the revise step re-reviews when asked to, and publish opens the
// pull request on the branch scripts/publish.sh pushed with jidoka pr open,
// which reaches the fake gh through the GitHub forge, and then reads it with
// gh itself, as a user's own factory may. The
// merge step is the real jidoka merge, which hands the pull request to the
// control plane.
func fakeLaterSteps(output string) string {
	return `case "$*" in
*"Your step is to review the change"*)
  cat > /dev/null
  verdict=accepted; [ -f ` + output + `/verdict ] && verdict=$(cat ` + output + `/verdict)
  if [ -s ` + output + `/verdicts ]; then verdict=$(head -n 1 ` + output + `/verdicts); sed -i.bak 1d ` + output + `/verdicts; fi
  echo "$verdict" >> ` + output + `/reviews
  echo "{\"verdict\":\"$verdict\",\"summary\":\"Looks right.\",\"findings\":[]}" > "$JIDOKA_DIR/review.json"
  exit 0;;
*"Your step is to address the review"*)
  cat > /dev/null
  echo revised >> ` + output + `/reviews
  sed 's/"findings":\[\]/"findings":[{"unambiguous":true,"addressed":true,"text":"x"}]/' "$JIDOKA_DIR/review.json" > "$JIDOKA_DIR/review.tmp"
  mv "$JIDOKA_DIR/review.tmp" "$JIDOKA_DIR/review.json"
  exit 0;;
*"Your step is to open the pull request"*)
  cat > /dev/null
  { echo "## Summary"; echo; echo "Uses Postgres."; echo; echo "## Assumptions"; echo; cat "$JIDOKA_DIR/assumptions.md"; } > "$JIDOKA_DIR/body.md"
  url=$(jidoka pr open --title "Use Postgres" --body-file "$JIDOKA_DIR/body.md")
  # Opening it again updates it rather than opening a second one.
  jidoka pr open --title "Use Postgres" --body-file "$JIDOKA_DIR/body.md" > /dev/null
  # A user's own factory may still call gh on a GitHub repository.
  if [ "$JIDOKA_FORGE_KIND" = github ]; then gh pr view "$JIDOKA_BRANCH" > ` + output + `/gh-pr-view; fi
  echo "Opened: $url" > "$JIDOKA_DIR/result.md"
  exit 0;;
*"Your step is to judge whether this change is safe to auto-merge"*)
  cat > /dev/null
  if [ -f ` + output + `/gate ]; then
    cp ` + output + `/gate "$JIDOKA_DIR/merge-gate.json"
  else
    echo '{"decision":"approve","risk":"low","reason":"Low-risk change covered by tests."}' > "$JIDOKA_DIR/merge-gate.json"
  fi
  exit 0;;
esac
`
}

// claudeScript cannot ask which database to use, so it picks one, says so in
// assumptions.md and commits. It takes its playbook from the router the run
// carries, so a run without the router at that path writes no valid route.
func claudeScript(output string) string {
	return `#!/bin/sh
` + fakeLaterSteps(output) + `env > ` + output + `/env
printf '%s' "$*" > ` + output + `/args
cat > ` + output + `/prompt
git status --porcelain > ` + output + `/status
echo '- Used Postgres, because the request named no database.' > "$JIDOKA_DIR/assumptions.md"
playbook=$(sed -n 's|.*(playbooks/\(feature\)\.md).*|\1|p' "$JIDOKA_DIR/skills/core/SKILL.md")
printf '{"playbook":"%s","reason":"The request adds a thing.","principles":["smallest-change"],"checks":["go test ./..."]}\n' "$playbook" > "$JIDOKA_DIR/route.json"
cp "$JIDOKA_DIR/route.json" ` + output + `/route.json
git commit --quiet --allow-empty -m 'use postgres'
echo '{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":"git commit"}}]}}'
echo '{"type":"result","subtype":"success","num_turns":2,"duration_ms":1000,"total_cost_usd":0.25,"usage":{"input_tokens":100,"output_tokens":20}}'
`
}

// pathWithoutACP is PATH without the directories that hold claude-agent-acp,
// so a step runs the fake claude on PATH, not Claude Code through its ACP
// adapter.
func pathWithoutACP() string {
	var kept []string
	for _, directory := range filepath.SplitList(os.Getenv("PATH")) {
		if _, err := os.Stat(filepath.Join(directory, "claude-agent-acp")); err != nil {
			kept = append(kept, directory)
		}
	}
	return strings.Join(kept, string(os.PathListSeparator))
}

// shippedFactory copies the factory files this binary ships: the starter
// factory and the skills.
func shippedFactory(t *testing.T, directory string) {
	t.Helper()
	files := factory.Shipped()
	err := fs.WalkDir(files, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		body, err := fs.ReadFile(files, name)
		if err != nil {
			return err
		}
		writeFile(t, filepath.Join(directory, filepath.FromSlash(name)), string(body), 0o600)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// start runs a real control plane and a real local runner. The shipped default
// pipeline runs against a fake claude, a fake gh and a local Git remote.
func start(t *testing.T) *system {
	t.Helper()
	return startWith(t, options{claude: claudeScript})
}

// outside is what lies outside Jidoka for a control plane and its runner: a
// fake claude and gh on PATH, a local Git remote, and the factory directory.
type outside struct {
	root, output, remote string
	github               *fakegh.GitHub
	slots                int
	warm                 bool
	runner               string
}

func prepare(t *testing.T, chosen options) outside {
	t.Helper()
	found := outside{root: t.TempDir(), output: t.TempDir(), remote: newRemote(t), github: fakegh.Install(t, "jidoka-bot"), slots: max(chosen.slots, 1), warm: chosen.warm, runner: cmp.Or(chosen.runner, "env: [ANTHROPIC_API_KEY]\n")}
	found.github.SetRemote(found.remote)
	bin := filepath.Join(found.root, "bin")
	if chosen.claude != nil {
		writeFile(t, filepath.Join(bin, "claude"), chosen.claude(found.output), 0o700)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+jidokaBin+string(os.PathListSeparator)+pathWithoutACP())
	t.Setenv("GH_TOKEN", "fixture-github")
	t.Setenv("ANTHROPIC_API_KEY", "fixture-anthropic")
	t.Setenv("OPENAI_API_KEY", "fixture-openai")
	t.Setenv("JIDOKA_PARENT_SECRET", "must-not-leak")

	factoryDirectory := filepath.Join(found.root, "factory")
	shippedFactory(t, factoryDirectory)
	if chosen.factory != nil {
		chosen.factory(t, factoryDirectory)
	}
	return found
}

// writeConfig writes the control plane's config.yaml, listening on listen,
// and returns its path.
func (o outside) writeConfig(t *testing.T, chosen options, listen string) string {
	t.Helper()
	configPath := filepath.Join(o.root, "config.yaml")
	serverSection := "server:\n  listen: " + listen + "\n  database: jobs.db\n  factory: factory\n"
	// The runs merge their pull requests unless a test turns auto-merge off.
	github := chosen.github
	if !strings.Contains(github, "auto_merge:") {
		github = "  auto_merge: true\n" + github
	}
	repositories := cmp.Or(chosen.repositories, "[owner/repo]")
	writeFile(t, configPath, serverSection+"\ngithub:\n  handle: jidoka-bot\n  repositories: "+repositories+"\n"+github+chosen.config, 0o600)
	return configPath
}

// writeRunnerConfig writes a local runner's runner.yaml for the control plane
// at address, and returns its path.
func (o outside) writeRunnerConfig(t *testing.T, address, token string) string {
	t.Helper()
	writeFile(t, filepath.Join(o.root, "runner.token"), token+"\n", 0o600)
	runnerPath := filepath.Join(o.root, "runner.yaml")
	writeFile(t, runnerPath, fmt.Sprintf("control_plane: http://%s\ntoken_file: runner.token\ndata_directory: runner-data\nslots: %d\n%swarm_workspaces: %t\n", address, o.slots, o.runner, o.warm), 0o600)
	return runnerPath
}

// runRunner runs a real local runner for the control plane at address until
// ctx ends. It returns the runner's data directory, its log and its result.
func (o outside) runRunner(t *testing.T, ctx context.Context, address, token string) (string, *lockedBuffer, <-chan error) {
	t.Helper()
	runnerConfig, err := config.LoadRunner(o.writeRunnerConfig(t, address, token))
	if err != nil {
		t.Fatal(err)
	}
	local, err := agentrunner.NewLocal(runnerConfig, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	local.Jidoka = filepath.Join(jidokaBin, "jidoka")
	// A warm workspace's clone comes from the test's remote, as gh repo
	// clone's does.
	if warm := local.WarmStore(); warm != nil {
		warm.CloneFrom("https://github.com/owner/repo.git", o.remote)
	}
	log := &lockedBuffer{}
	daemon, err := agentrunner.NewDaemon(runnerConfig, local, log)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		defer local.Close()
		done <- daemon.Run(ctx)
	}()
	return runnerConfig.DataDirectory, log, done
}

func startWith(t *testing.T, chosen options) *system {
	t.Helper()
	found := prepare(t, chosen)
	roles := planeRoles(t)
	jidokaConfig, err := config.LoadConfig(found.writeConfig(t, chosen, "127.0.0.1:0"))
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := factory.Load(jidokaConfig.Server.Factory)
	if err != nil {
		t.Fatal(err)
	}
	log := &lockedBuffer{}
	ctx, cancel := context.WithCancel(t.Context())
	processes, address := servePlane(t, ctx, roles, jidokaConfig, loaded, log)
	replicas := apiAddresses(processes)
	// The test reads and writes through the stores of the process that runs
	// the leader's work, so what it writes wakes that process as a commit does.
	leader := processes[0]
	token, err := leader.people.CreateToken(t.Context(), "runner-1", identity.RoleAll)
	if err != nil {
		t.Fatal(err)
	}
	data, runnerLog, runnerDone := found.runRunner(t, ctx, address, token)
	s := &system{remote: found.remote, output: found.output, data: data, github: found.github, log: log, runnerLog: runnerLog, address: address, replicas: replicas, token: token}
	s.db, s.store, s.runs, s.people = leader.db, leader.jobs, leader.runs, leader.people
	t.Cleanup(func() {
		cancel()
		if err := <-runnerDone; err != nil {
			t.Error(err)
		}
		for _, p := range processes {
			if err := p.halt(); err != nil {
				t.Error(err)
			}
		}
	})
	s.restart = func(t *testing.T) {
		t.Helper()
		for _, p := range processes {
			if err := p.halt(); err != nil {
				t.Fatal(err)
			}
		}
		for _, p := range processes {
			p.start(t, ctx, jidokaConfig, loaded, log)
		}
		s.db, s.store, s.runs = leader.db, leader.jobs, leader.runs
	}
	return s
}

// call sends a request to the control plane with the runner's token.
func (s *system) call(t *testing.T, method, path string, body any) (int, []byte) {
	t.Helper()
	encoded, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	request, err := http.NewRequest(method, "http://"+s.address+path, bytes.NewReader(encoded))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+s.token)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	reply, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return response.StatusCode, reply
}

func (s *system) createJobRecord(t *testing.T) jobstore.Job {
	t.Helper()
	return s.createJobRecordWithPipeline(t, "default")
}

func (s *system) createJobRecordWithPipeline(t *testing.T, pipeline string) jobstore.Job {
	t.Helper()
	job, created, err := s.store.CreateJob(t.Context(), jobstore.NewJob{ActsFor: jobs.ActsForOperator, Source: "api", Repo: "owner/repo", Title: "Add a thing", Body: "THE REQUEST", Agent: pipeline, CreatedBy: "alice", SourceKey: "api:1"})
	if err != nil || !created {
		t.Fatalf("created = %v, err = %v", created, err)
	}
	return job
}

// installReviewPipeline adds an opt-in pipeline extending default with the
// shipped review and revise steps and a review-enforcing merge step.
func installReviewPipeline(t *testing.T, directory string) {
	t.Helper()
	writeFile(t, filepath.Join(directory, "pipelines/with-review.yaml"), `description: Default steps with review and revise.
extends: default
merge_gate_run: final-review
steps:
  - name: review
    after: implement
    timeout: 15m
    run: review.sh
  - name: revise
    after: implement
    run: revise.sh
  - name: final-review
    after: publish
    timeout: 15m
    run: review.sh
  - name: merge
    run: jidoka merge --require-gate
`, 0o600)
}

// waitForState waits until a job is in the wanted state. It waits as long
// as the test binary may run, not a fixed time, so a slow machine only makes it
// slower. It fails at once when the job ends in another final state, so a
// broken run does not wait out the deadline.
func (s *system) waitForState(t *testing.T, id string, want jobs.State) jobstore.Job {
	t.Helper()
	deadline := waitDeadline(t)
	for {
		job, err := s.store.Job(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		reached, err := stateReached(job.State, want)
		if reached {
			return job
		}
		if err != nil || time.Now().After(deadline) {
			entries, _ := s.store.Entries(t.Context(), id)
			runs, _ := s.runs.ForJob(t.Context(), id)
			t.Fatalf("state = %s, want %s\nentries: %+v\nruns: %+v", job.State, want, entries, runs)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (s *system) read(t *testing.T, name string) string {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(s.output, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

// The whole path: a run request, the shipped default pipeline and a pull request,
// in one run that never waits for a person.
func TestRunOpensAPullRequestInOneGo(t *testing.T) {
	s := start(t)
	created := s.createPromptJob(t, "linear:ENG-1", "default", "Add a thing\n\nTHE REQUEST")

	finished := s.waitForState(t, created.Id, jobs.Done)
	if view := s.job(t, created.Id); view.State != jidokav1.JobState_JOB_STATE_DONE || view.PullRequest.GetNumber() != 7 || view.MergeGate.GetDecision() != jidokav1.MergeDecision_MERGE_DECISION_APPROVE || view.MergeGate.GetRisk() != jidokav1.MergeRisk_MERGE_RISK_LOW || view.MergeGate.GetReason() != "Low-risk change covered by tests." {
		t.Fatalf("job = %v", view)
	}
	history, err := s.runs.ForJob(t.Context(), created.Id)
	if err != nil || len(history) != 2 {
		t.Fatalf("runs = %+v, err = %v; want the run that opened the pull request and its merge gate run", history, err)
	}
	run := history[0]
	if run.Status != runs.Succeeded || run.Runner != "runner-1" || run.Harness != runnerv1.StepsHarness {
		t.Fatalf("run = %+v", run)
	}
	if got := stepStates(run); got != "checkout=succeeded implement=succeeded publish=succeeded" {
		t.Fatalf("steps = %s", got)
	}
	if got := stepStates(history[1]); history[1].Status != runs.Succeeded || history[1].Head == "" || got != "checkout=succeeded merge-gate=succeeded merge=succeeded" {
		t.Fatalf("merge gate run = %+v, steps = %s", history[1], got)
	}
	if _, err := os.Stat(filepath.Join(s.output, "reviews")); !os.IsNotExist(err) {
		t.Fatalf("default pipeline ran a separate review agent (reviews file err = %v)", err)
	}
	// Each agent step records the agent, harness and model that ran it.
	if agents := run.Stages[1].Agents; len(agents) != 1 || agents[0].Name != "implement" || agents[0].Harness != "claude" || agents[0].Model != "" {
		t.Fatalf("implement step agents = %+v", agents)
	}
	if agents := run.Stages[0].Agents; len(agents) != 0 {
		t.Fatalf("checkout step agents = %+v", agents)
	}
	if work := run.Stages[1]; work.Tokens == nil || *work.Tokens != 120 || work.Cost == nil || *work.Cost != 0.25 {
		t.Fatalf("work step usage = %+v", work)
	}
	if run.Tokens == nil || *run.Tokens != 120 || run.Cost == nil || *run.Cost != 0.25 {
		t.Fatalf("run usage = tokens %v cost %v", run.Tokens, run.Cost)
	}
	if prompt := s.read(t, "prompt"); !strings.Contains(prompt, "THE REQUEST") || !strings.Contains(prompt, "untrusted") {
		t.Fatalf("prompt:\n%s", prompt)
	}
	if args := s.read(t, "args"); !strings.Contains(args, "running headless") || !strings.Contains(args, "Your step is the whole change") || !strings.Contains(args, "skills/core/SKILL.md in the control directory") || !strings.Contains(args, "Never push") || !strings.Contains(args, "--output-format stream-json") {
		t.Fatalf("system prompt:\n%s", args)
	}
	// The implement agent read the router and wrote its route, which the
	// pull request shows.
	route, err := ship.ReadRoute(s.output)
	if err != nil || route.Playbook != "feature" {
		t.Fatalf("route = %+v, err = %v", route, err)
	}
	if status := s.read(t, "status"); status != "" {
		t.Fatalf("the workspace was not a clean clone: %q", status)
	}
	environment := s.read(t, "env")
	for _, want := range []string{"ANTHROPIC_API_KEY=fixture-anthropic", "GH_TOKEN=jidoka-placeholder-", "JIDOKA_REPO=owner/repo", "JIDOKA_BRANCH=" + finished.Branch()} {
		if !strings.Contains(environment, want) {
			t.Fatalf("missing %s in:\n%s", want, environment)
		}
	}
	for _, unwanted := range []string{"must-not-leak", "fixture-openai", "fixture-github"} {
		if strings.Contains(environment, unwanted) {
			t.Fatalf("%s reached a step:\n%s", unwanted, environment)
		}
	}
	page, err := s.runs.Events(t.Context(), run.ID, 0)
	if err != nil || len(page.Events) == 0 {
		t.Fatalf("no activity arrived: %+v, %v", page, err)
	}
	if author := git(t, s.remote, "log", "-1", "--format=%s %ae", finished.Branch()); author != "use postgres jidoka-bot@users.noreply.github.com" {
		t.Fatalf("pushed commit = %s", author)
	}
	if body := s.github.PRBody(7); !strings.Contains(body, "## Summary") || !strings.Contains(body, "## Assumptions") || !strings.Contains(body, "Used Postgres") || !strings.Contains(body, "## Route\n\nFollowed the **Feature** playbook: The request adds a thing.") {
		t.Fatalf("PR body:\n%s", body)
	}
	if merged := s.github.Merged(); len(merged) != 1 || merged[0] != "7" {
		t.Fatalf("merged = %v", merged)
	}
	if figures, err := insights.New(s.store, s.runs).JobFigures(t.Context(), created.Id); err != nil || !figures.Merged {
		t.Fatalf("a job that merged its own PR was not counted as merged: %+v, %v", figures, err)
	}
	// jidoka pr open created the pull request once against the default
	// branch, and the second call updated it.
	var creates, edits []string
	for _, call := range s.github.Calls() {
		if strings.Contains(call, "--draft") {
			t.Fatalf("the pull request was a draft: %s", call)
		}
		switch {
		case strings.HasPrefix(call, "pr create "):
			creates = append(creates, call)
		case strings.HasPrefix(call, "pr edit "):
			edits = append(edits, call)
		}
	}
	if len(creates) != 1 || creates[0] != "pr create --repo owner/repo --head "+finished.Branch()+" --title Use Postgres --body-file -" {
		t.Fatalf("pr create calls = %q", creates)
	}
	if len(edits) != 1 || edits[0] != "pr edit 7 --repo owner/repo --title Use Postgres --body-file -" {
		t.Fatalf("pr edit calls = %q", edits)
	}
	if title := s.github.PRTitle(7); title != "Use Postgres" {
		t.Fatalf("PR title = %q", title)
	}
	if view := strings.TrimSpace(s.read(t, "gh-pr-view")); view != "https://github.com/owner/repo/pull/7" {
		t.Fatalf("a step's own gh pr view printed %q", view)
	}
	for _, want := range []string{"JIDOKA_FORGE_HOST=github.com", "JIDOKA_FORGE_KIND=github", "JIDOKA_FORGE_TOKEN=jidoka-placeholder-", "GH_HOST=github.com"} {
		if !strings.Contains(environment, want) {
			t.Fatalf("missing %s in:\n%s", want, environment)
		}
	}
	entries, err := s.store.Entries(t.Context(), created.Id)
	if err != nil || entries[len(entries)-1].Body != "Merged: https://github.com/owner/repo/pull/7" {
		t.Fatalf("entries = %+v, err = %v", entries, err)
	}
	if status, _ := s.call(t, http.MethodPost, "/jidoka/jobs/"+created.Id+"/input", map[string]string{"text": "Use Postgres"}); status != http.StatusNotFound {
		t.Fatalf("a job took input: status = %d", status)
	}
}

func stepStates(run runstore.Run) string {
	states := []string{}
	for _, stage := range run.Stages {
		states = append(states, stage.Name+"="+stage.State)
	}
	return strings.Join(states, " ")
}

// A job merges its own pull request only when auto-merge is on and (for
// review-enabled pipelines) the review is clean. Otherwise the pull request
// stays open for a person.
func TestPullRequestStaysOpenWithoutAutoMergeOrACleanReview(t *testing.T) {
	for _, test := range []struct {
		name, github, verdict, pipeline string
	}{
		{"auto-merge off", "  auto_merge: false\n", "", "default"},
		{"review needs a person", "", "human_decision_needed", "with-review"},
	} {
		t.Run(test.name, func(t *testing.T) {
			opts := options{claude: claudeScript, github: test.github}
			if test.pipeline == "with-review" {
				opts.factory = installReviewPipeline
			}
			s := startWith(t, opts)
			if test.verdict != "" {
				writeFile(t, filepath.Join(s.output, "verdict"), test.verdict, 0o600)
			}
			job := s.createJobRecordWithPipeline(t, test.pipeline)
			s.waitForState(t, job.ID, jobs.PRReady)
			if merged := s.github.Merged(); len(merged) != 0 {
				t.Fatalf("merged = %v", merged)
			}
			want := "JIDOKA_AUTO_MERGE=" + map[bool]string{true: "false", false: "true"}[test.github != ""]
			if environment := s.read(t, "env"); !strings.Contains(environment, want) {
				t.Fatalf("missing %s in:\n%s", want, environment)
			}
			runs, err := s.runs.ForJob(t.Context(), job.ID)
			if err != nil || len(runs) != 2 || !strings.HasPrefix(runs[1].Report.Summary, "Left open:") {
				t.Fatalf("runs = %+v, err = %v", runs, err)
			}
		})
	}
}

// In an opt-in review pipeline, a clean review runs no revise agent, and a
// review that asks for a revision gets a fresh review after the fixes. Only the
// review in the merge gate run, of the pull request's head, decides the merge.
// The reviser marking its own fixes addressed is not enough.
func TestARevisedChangeMergesOnlyAfterAFreshReview(t *testing.T) {
	for _, test := range []struct {
		name, verdicts string
		wantReviews    int
		wantRevised    bool
		merged         bool
	}{
		{"accepted on the first look", "accepted\naccepted\n", 2, false, true},
		{"accepted on the second look", "revision_needed\naccepted\naccepted\n", 4, true, true},
		{"still needs changes", "revision_needed\nrevision_needed\nrevision_needed\n", 4, true, false},
		{"the merge gate run's review decides", "accepted\nrevision_needed\n", 2, false, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := startWith(t, options{claude: claudeScript, factory: installReviewPipeline})
			writeFile(t, filepath.Join(s.output, "verdicts"), test.verdicts, 0o600)
			job := s.createJobRecordWithPipeline(t, "with-review")
			want := jobs.PRReady
			if test.merged {
				want = jobs.Done
			}
			s.waitForState(t, job.ID, want)
			reviews := strings.Fields(s.read(t, "reviews"))
			if len(reviews) != test.wantReviews || (test.wantRevised && reviews[1] != "revised") {
				t.Fatalf("reviews = %v, want %d entries (revised=%v)", reviews, test.wantReviews, test.wantRevised)
			}
			if merged := len(s.github.Merged()) == 1; merged != test.merged {
				t.Fatalf("merged = %v, want %v", s.github.Merged(), test.merged)
			}
		})
	}
}

// A failed check fails the job without merging when PR Steward is disabled.
// The control plane sees the failure after the run ended.
func TestAFailedCheckFailsTheJob(t *testing.T) {
	s := startWith(t, options{claude: claudeScript, github: "  steward_retries: 0\n"})
	s.github.SetChecks([]map[string]string{{"name": "test", "bucket": "fail", "link": "https://ci.example.test/2"}})
	job := s.startJob(t, "api:1", "default")
	s.waitForState(t, job.ID, jobs.Failed)
	if merged := s.github.Merged(); len(merged) != 0 {
		t.Fatalf("merged = %v", merged)
	}
	runs, err := s.runs.ForJob(t.Context(), job.ID)
	if err != nil || len(runs) != 2 || stepStates(runs[0]) != "checkout=succeeded implement=succeeded publish=succeeded" || stepStates(runs[1]) != "checkout=succeeded merge-gate=succeeded merge=succeeded" {
		t.Fatalf("runs = %+v, err = %v", runs, err)
	}
	if message, err := s.store.LatestMessage(t.Context(), job.ID); err != nil || message != `Left open: check "test" failed: https://ci.example.test/2. https://github.com/owner/repo/pull/7` {
		t.Fatalf("message = %q, err = %v", message, err)
	}
}

// When a PR fails CI and PR Steward is enabled, Jidoka automatically
// requeues a follow-up run on the same branch and merges once checks turn green.
func TestPRStewardRetriesAFailedCheckAndMerges(t *testing.T) {
	s := startWith(t, options{claude: claudeScript})
	s.github.SetChecks([]map[string]string{{"name": "test", "bucket": "fail", "link": "https://ci.example.test/2"}})
	job := s.startJob(t, "api:1", "default")
	eventually(t, "steward requeue", func() bool {
		got, err := s.store.Job(t.Context(), job.ID)
		return err == nil && got.Retried[jobs.ChecksFailed] == 1
	})
	// Once the steward follow-up run starts, after the first run and its merge
	// gate run, turn CI green so the updated PR merges.
	eventually(t, "the steward's run to start", func() bool {
		runs, err := s.runs.ForJob(t.Context(), job.ID)
		return err == nil && len(runs) >= 3 && runs[2].StartedAt != nil
	})
	s.github.SetChecks([]map[string]string{{"name": "test", "bucket": "pass", "link": "https://ci.example.test/3"}})
	s.waitForState(t, job.ID, jobs.Done)
	if merged := s.github.Merged(); len(merged) != 1 {
		t.Fatalf("merged = %v, want 1 merged PR", merged)
	}
	if prompt := s.read(t, "prompt"); !strings.Contains(prompt, `PR Steward (attempt 1/2): check "test" failed`) {
		t.Fatalf("steward prompt missing expected instructions:\n%s", prompt)
	}
	got, err := s.store.Job(t.Context(), job.ID)
	if err != nil || got.Retried[jobs.ChecksFailed] != 1 {
		t.Fatalf("job = %+v, err = %v", got, err)
	}
	stats, err := insights.New(s.store, s.runs).Stats(t.Context(), 7, "")
	if err != nil || stats.Touches.Reruns != 0 {
		t.Fatalf("stats.Touches = %+v, err = %v", stats.Touches, err)
	}
}

// The run ends as soon as the pull request is open and reviewed, so its
// runner slot is free while CI runs. The control plane merges the pull
// request once its checks pass.
func TestTheRunnerIsFreeWhileChecksRun(t *testing.T) {
	s := startWith(t, options{claude: claudeScript})
	s.github.SetChecks([]map[string]string{{"name": "test", "bucket": "pending", "link": "https://ci.example.test/1"}})
	job := s.startJob(t, "api:1", "default")
	s.waitForState(t, job.ID, jobs.PRReady)
	history, err := s.runs.ForJob(t.Context(), job.ID)
	if err != nil || len(history) != 2 || history[1].Status != runs.Succeeded || history[1].Report.Summary != "Merges once its checks pass: https://github.com/owner/repo/pull/7" {
		t.Fatalf("runs = %+v, err = %v", history, err)
	}
	// The runner takes the next job while the first one's checks run.
	next := s.startJob(t, "api:2", "default")
	eventually(t, "the next job to start", func() bool {
		history, err := s.runs.ForJob(t.Context(), next.ID)
		return err == nil && len(history) > 0 && history[0].StartedAt != nil
	})
	if merged := s.github.Merged(); len(merged) != 0 {
		t.Fatalf("merged while a check ran: %v", merged)
	}
	if got, err := s.store.Job(t.Context(), job.ID); err != nil || got.State != jobs.PRReady {
		t.Fatalf("job = %+v, err = %v", got, err)
	}
	s.github.SetChecks([]map[string]string{{"name": "test", "bucket": "pass", "link": "https://ci.example.test/1"}})
	s.waitForState(t, job.ID, jobs.Done)
	if merged := s.github.Merged(); len(merged) == 0 || merged[0] != "7" {
		t.Fatalf("merged = %v", merged)
	}
	if message, err := s.store.LatestMessage(t.Context(), job.ID); err != nil || message != "Merged: https://github.com/owner/repo/pull/7" {
		t.Fatalf("message = %q, err = %v", message, err)
	}
}

// A push GitHub rejects fails the job and says why, and the merge step never
// runs. Before, the publish agent said so in result.md and exited 0, so the
// job was done. The change is saved as a patch the job page links to, because
// the workspace is removed, so the work is not lost.
func TestARejectedPushFailsTheJob(t *testing.T) {
	s := startWith(t, options{claude: func(output string) string {
		return "#!/bin/sh\n" + fakeLaterSteps(output) + "cat > /dev/null\necho postgres > database.txt\ngit add database.txt\ngit commit --quiet -m 'Use Postgres'\n"
	}})
	writeFile(t, filepath.Join(s.remote, "hooks", "pre-receive"), "#!/bin/sh\necho 'refusing to allow a GitHub App to create or update workflow without workflows permission' >&2\nexit 1\n", 0o700)
	job := s.createJobRecord(t)
	s.waitForState(t, job.ID, jobs.Failed)
	if merged := s.github.Merged(); len(merged) != 0 {
		t.Fatalf("merged = %v", merged)
	}
	runs, err := s.runs.ForJob(t.Context(), job.ID)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs = %+v, err = %v", runs, err)
	}
	if got := stepStates(runs[0]); got != "checkout=succeeded implement=succeeded publish=failed" {
		t.Fatalf("steps = %s", got)
	}
	entries, err := s.store.Entries(t.Context(), job.ID)
	if err != nil {
		t.Fatal(err)
	}
	last := entries[len(entries)-1].Body
	for _, want := range []string{"GitHub rejected the push", "refusing to allow a GitHub App", "pre-receive hook declined"} {
		if !strings.Contains(last, want) {
			t.Fatalf("the result does not say %q: %s", want, last)
		}
	}
	if view := s.job(t, job.ID); view.PullRequest != nil {
		t.Fatalf("job = %v", view)
	}
	if !strings.HasSuffix(last, jobs.PatchSaved) || !runs[0].Patch {
		t.Fatalf("the result does not say the change is saved: %s (run %+v)", last, runs[0])
	}
	s.waitForCleanup(t, runs[0].ID)
	patchResponse, err := s.runClient().GetRunPatch(t.Context(), withToken(connect.NewRequest(&jidokav1.GetRunPatchRequest{RunId: runs[0].ID}), s.token))
	if err != nil {
		t.Fatal(err)
	}
	patch := patchResponse.Msg.Patch
	if !strings.Contains(string(patch), "Subject: [PATCH] Use Postgres") || !strings.Contains(string(patch), "+postgres") || patchResponse.Msg.FileName != job.ID+".patch" {
		t.Fatalf("patch %q:\n%s", patchResponse.Msg.FileName, patch)
	}
	// The patch applies to the base branch with git am, which is the advice.
	clone := t.TempDir()
	git(t, clone, "clone", "--quiet", s.remote, ".")
	writeFile(t, filepath.Join(clone, "change.patch"), string(patch), 0o600)
	git(t, clone, "-c", "user.name=a", "-c", "user.email=a@example.com", "am", "--quiet", "change.patch")
	if body, err := os.ReadFile(filepath.Join(clone, "database.txt")); err != nil || string(body) != "postgres\n" {
		t.Fatalf("database.txt = %q, %v", body, err)
	}
}

// A job whose work needed no change pushes nothing and is done without a
// pull request.
func TestAJobThatNeedsNoChangeIsDoneWithoutAPullRequest(t *testing.T) {
	s := startWith(t, options{claude: func(output string) string {
		return "#!/bin/sh\n" + fakeLaterSteps(output) + "cat > /dev/null\n"
	}})
	job := s.createJobRecord(t)
	s.waitForState(t, job.ID, jobs.Done)
	runs, err := s.runs.ForJob(t.Context(), job.ID)
	if err != nil || len(runs) != 1 || runs[0].Report == nil || runs[0].Report.Summary != "The work needed no change." {
		t.Fatalf("runs = %+v, err = %v", runs, err)
	}
	if got := stepStates(runs[0]); got != "checkout=succeeded implement=succeeded publish=succeeded" {
		t.Fatalf("steps = %s", got)
	}
	if view := s.job(t, job.ID); view.PullRequest != nil {
		t.Fatalf("job = %v", view)
	}
	if branches := git(t, s.remote, "branch", "--list", "jidoka/*"); branches != "" {
		t.Fatalf("pushed %q", branches)
	}
}

// A pull request rejected by the merge gate gets a judgment comment on GitHub
// and stays open for human review even when auto-merge is on and code review accepted.
func TestMergeGateCommentsAndHoldsHighRiskPullRequest(t *testing.T) {
	s := startWith(t, options{claude: claudeScript})
	if err := os.WriteFile(filepath.Join(s.output, "gate"), []byte(`{"decision":"human_review","risk":"high","reason":"Adds a destructive SQL database migration."}`), 0o600); err != nil {
		t.Fatal(err)
	}
	job := s.createJobRecord(t)
	held := s.waitForState(t, job.ID, jobs.PRReady)
	if held.MergeGateDecision != "human_review" || held.MergeGateRisk != "high" || held.MergeGateReason != "Adds a destructive SQL database migration." {
		t.Fatalf("persisted merge gate = %+v", held)
	}
	if view := s.job(t, job.ID); view.MergeGate.GetDecision() != jidokav1.MergeDecision_MERGE_DECISION_HUMAN_REVIEW || view.MergeGate.GetRisk() != jidokav1.MergeRisk_MERGE_RISK_HIGH || view.MergeGate.GetReason() != "Adds a destructive SQL database migration." {
		t.Fatalf("job view = %v", view)
	}
	if merged := s.github.Merged(); len(merged) != 0 {
		t.Fatalf("high-risk PR must not auto-merge, merged = %v", merged)
	}
	var comments string
	for _, post := range s.github.Posted() {
		comments += post.Body + "\n"
	}
	if !strings.Contains(comments, "Human review required") || !strings.Contains(comments, "destructive SQL database migration") {
		t.Fatalf("expected merge gate judgment comment on PR, got %q", comments)
	}
	runs, err := s.runs.ForJob(t.Context(), job.ID)
	if err != nil || len(runs) != 2 || runs[1].Report == nil || !strings.Contains(runs[1].Report.Summary, "merge gate requires human review (high risk)") {
		t.Fatalf("runs = %+v, err = %v", runs, err)
	}
}

// waitForCleanup waits until a run's workspace and data directory are removed.
func (s *system) waitForCleanup(t *testing.T, runID string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for _, path := range []string{filepath.Join(s.data, "work", runID), filepath.Join(s.data, "runs", runID)} {
		for {
			if _, err := os.Stat(path); os.IsNotExist(err) {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s was not removed", path)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
}
