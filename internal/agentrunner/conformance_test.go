package agentrunner

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/LeonBerner/tsune/api/runner/sdk"
	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	"github.com/LeonBerner/tsune/internal/dockerrunner"
	"github.com/LeonBerner/tsune/internal/kuberunner"
	"github.com/LeonBerner/tsune/internal/porttest"
	"github.com/LeonBerner/tsune/internal/runner"
	"github.com/LeonBerner/tsune/internal/splittest"
)

func TestMain(m *testing.M) {
	porttest.Refuse()
	switch os.Getenv("TSUNE_TEST_ROLE") {
	case "kubectl":
		os.Exit(fakeKubectl(os.Args[1:]))
	case "pod":
		os.Exit(fakePod())
	case "container":
		os.Exit(fakeContainer())
	case "docker":
		os.Exit(fakeDocker(os.Args[1:]))
	case "docker-sandbox":
		os.Exit(fakeDockerSandbox())
	case "linger":
		fmt.Println("lingering")
		time.Sleep(10 * time.Minute)
		os.Exit(0)
	}
	fixtures, err := setUpFixtures()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	code := porttest.Code(splittest.Main(m), "")
	_ = os.RemoveAll(fixtures)
	os.Exit(code)
}

func setUpFixtures() (string, error) {
	directory, err := os.MkdirTemp("", "tsune-agentrunner-")
	if err != nil {
		return "", err
	}
	bin, docker := filepath.Join(directory, "bin"), filepath.Join(directory, "docker")
	fakeBin = bin
	for _, made := range []string{bin, docker} {
		if err := os.Mkdir(made, 0o700); err != nil {
			return directory, err
		}
	}
	binary, err := os.Executable()
	if err != nil {
		return directory, err
	}
	if err := os.WriteFile(filepath.Join(bin, "kubectl"), []byte(fmt.Sprintf("#!/bin/sh\nTSUNE_TEST_ROLE=kubectl exec %q \"$@\"\n", binary)), 0o700); err != nil {
		return directory, err
	}
	if err := writeFakeDocker(bin, docker, "", "claude,codex"); err != nil {
		return directory, err
	}
	for name, value := range map[string]string{
		"GIT_CONFIG_GLOBAL":   os.DevNull,
		"PATH":                bin + string(os.PathListSeparator) + os.Getenv("PATH"),
		"GH_TOKEN":            "fixture-github",
		"ANTHROPIC_API_KEY":   "fixture-anthropic",
		"TSUNE_PARENT_SECRET": "must-not-leak",
	} {
		if err := os.Setenv(name, value); err != nil {
			return directory, err
		}
	}
	return directory, nil
}

var fakeBin string

type runnerType struct {
	name  string
	build func(t *testing.T, data string) (sdk.Executor, Settings)
}

const secretValues = "GH_TOKEN=fixture-github\nANTHROPIC_API_KEY=fixture-anthropic\n"

func buildLocal(t *testing.T, data string) (sdk.Executor, Settings) {
	t.Helper()
	runnerConfig := Settings{DataDirectory: data, Slots: 1, Env: []string{"ANTHROPIC_API_KEY"}, WarmWorkspaces: true}
	local, err := NewLocal(runnerConfig, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(local.Close)
	return local, runnerConfig
}

func buildKubernetes(t *testing.T, data string) (sdk.Executor, Settings) {
	t.Helper()
	state := t.TempDir()
	if err := os.WriteFile(filepath.Join(state, "secret-tsune-agent"), []byte(secretValues), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		jobs, _ := filepath.Glob(jobPath(state, "*"))
		for _, job := range jobs {
			stopFakeJob(job)
		}
	})
	fakeEgress(t, state)
	runnerConfig := Settings{DataDirectory: data, Slots: 1, Env: []string{"ANTHROPIC_API_KEY"}, Kubernetes: &kuberunner.Settings{Context: state, Namespace: "runners", Image: "registry.test/runner@sha256:" + strings.Repeat("a", 64), Secret: "tsune-agent", ProxyURL: "http://" + fakeEgressHost}}
	executor, err := NewKubernetes(runnerConfig)
	if err != nil {
		t.Fatal(err)
	}
	return executor, runnerConfig
}

type fakeDockerContainer struct {
	Name   string            `json:"name"`
	Labels map[string]string `json:"labels"`
}

func fakeDocker(args []string) int {
	state := os.Getenv("FAKE_DOCKER_STATE")
	fail := func(message string) int { fmt.Fprintln(os.Stderr, message); return 1 }
	if len(args) == 0 {
		return fail("fake docker: missing subcommand")
	}
	switch args[0] {
	case "info":
		runtimes := os.Getenv("FAKE_DOCKER_RUNTIMES")
		if runtimes == "" {
			runtimes = `{"runc":{"path":"runc"},"runsc":{"path":"/usr/bin/runsc"}}`
		}
		fmt.Print(runtimes)
		return 0
	case "ps":
		return psFakeDocker(state, args[1:])
	case "rm":
		name := args[len(args)-1]
		stopFakeDockerContainer(state, name)
		return 0
	case "network":
		fmt.Print(`{"Driver":"bridge","IPAM":{"Config":[{"Subnet":"127.0.0.0/8","Gateway":"127.0.0.1"}]}}`)
		return 0
	case "run":
		return runFakeDocker(state, args[1:])
	default:
		return fail("fake docker: unknown subcommand: " + args[0])
	}
}

func psFakeDocker(state string, args []string) int {
	filters := map[string]string{}
	for i := 0; i < len(args); i++ {
		if args[i] == "--filter" && i+1 < len(args) {
			i++
			if kv, ok := strings.CutPrefix(args[i], "label="); ok {
				k, v, hasEq := strings.Cut(kv, "=")
				if hasEq {
					filters[k] = v
				} else {
					filters[k] = ""
				}
			}
		} else if kv, ok := strings.CutPrefix(args[i], "--filter=label="); ok {
			k, v, hasEq := strings.Cut(kv, "=")
			if hasEq {
				filters[k] = v
			} else {
				filters[k] = ""
			}
		}
	}
	entries, err := os.ReadDir(state)
	if err != nil {
		return 0
	}
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), "container-") || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		body, err := os.ReadFile(filepath.Join(state, entry.Name()))
		if err != nil {
			continue
		}
		var container fakeDockerContainer
		if err := json.Unmarshal(body, &container); err != nil {
			continue
		}
		matched := true
		for k, want := range filters {
			got, ok := container.Labels[k]
			if !ok || (want != "" && got != want) {
				matched = false
				break
			}
		}
		if matched {
			fmt.Println(container.Name)
		}
	}
	return 0
}

func runFakeDocker(state string, args []string) int {
	fail := func(message string) int { fmt.Fprintln(os.Stderr, message); return 1 }
	var name, entrypoint string
	mounts := map[string]string{}
	labels := map[string]string{}
	env := []string{"PATH=" + os.Getenv("PATH")}
	i := 0
	for i < len(args) {
		arg := args[i]
		if !strings.HasPrefix(arg, "-") {
			break
		}
		switch arg {
		case "--rm", "--read-only":
			i++
		case "--name":
			name = args[i+1]
			i += 2
		case "--entrypoint":
			entrypoint = args[i+1]
			i += 2
		case "-v":
			parts := strings.Split(args[i+1], ":")
			if len(parts) >= 2 {
				mounts[parts[1]] = parts[0]
			}
			i += 2
		case "-e":
			spec := args[i+1]
			if strings.Contains(spec, "=") {
				env = append(env, spec)
			} else if val, ok := os.LookupEnv(spec); ok {
				// This machine is the container's host too.
				env = append(env, spec+"="+strings.ReplaceAll(val, "host.docker.internal", "127.0.0.1"))
			}
			i += 2
		case "--label":
			k, v, _ := strings.Cut(args[i+1], "=")
			labels[k] = v
			i += 2
		case "--user", "-w":
			i += 2
		default:
			if strings.Contains(arg, "=") {
				i++
			} else {
				i += 2
			}
		}
	}
	if i >= len(args) {
		return fail("fake docker: missing image")
	}
	cmdArgs := args[i+1:]
	if entrypoint == "sh" && len(cmdArgs) >= 2 && cmdArgs[0] == "-c" {
		if probed := os.Getenv("FAKE_DOCKER_HARNESSES"); probed != "" {
			for _, h := range strings.Split(probed, ",") {
				fmt.Println(strings.TrimSpace(h))
			}
			return 0
		}
		cmd := exec.Command("sh", cmdArgs...)
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			return 1
		}
		return 0
	}
	binary, err := os.Executable()
	if err != nil {
		return fail(err.Error())
	}
	env = append(env,
		"TSUNE_TEST_ROLE=docker-sandbox",
		"FAKE_DOCKER_EXCHANGE="+mounts[dockerrunner.ExchangeDirectory],
		"FAKE_DOCKER_WORK="+filepath.Dir(mounts[dockerrunner.WorkDirectory+"/workspace"]),
		"FAKE_DOCKER_HOME="+mounts[dockerrunner.HomeDirectory],
	)
	proc := exec.Command(binary)
	proc.Env = env
	proc.Stdout = os.Stdout
	proc.Stderr = os.Stderr
	proc.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := proc.Start(); err != nil {
		return fail(err.Error())
	}
	pidFile := filepath.Join(state, "pid-"+name)
	metaFile := filepath.Join(state, "container-"+name+".json")
	if metaBody, err := json.Marshal(fakeDockerContainer{Name: name, Labels: labels}); err == nil {
		_ = os.WriteFile(metaFile, metaBody, 0o600)
	}
	_ = os.WriteFile(pidFile, []byte(strconv.Itoa(proc.Process.Pid)), 0o600)
	err = proc.Wait()
	_ = os.Remove(pidFile)
	_ = os.Remove(metaFile)
	if err != nil {
		return 1
	}
	return 0
}

func stopFakeDockerContainer(state, name string) {
	_ = os.Remove(filepath.Join(state, "container-"+name+".json"))
	pidFile := filepath.Join(state, "pid-"+name)
	body, err := os.ReadFile(pidFile)
	if err != nil {
		return
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(body)))
	if pid <= 0 {
		return
	}
	_ = syscall.Kill(-pid, syscall.SIGTERM)
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if syscall.Kill(-pid, 0) != nil {
			_ = os.Remove(pidFile)
			return
		}
	}
	_ = syscall.Kill(-pid, syscall.SIGKILL)
	_ = os.Remove(pidFile)
}

func fakeDockerSandbox() int {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
	defer stop()
	err := dockerrunner.Inside(
		ctx,
		os.Getenv("FAKE_DOCKER_EXCHANGE"),
		os.Getenv("FAKE_DOCKER_WORK"),
		os.Getenv("FAKE_DOCKER_HOME"),
	)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

func installFakeDocker(t *testing.T, runtimes, harnesses string) string {
	t.Helper()
	bin := t.TempDir()
	state := t.TempDir()
	if err := writeFakeDocker(bin, state, runtimes, harnesses); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return state
}

func writeFakeDocker(bin, state, runtimes, harnesses string) error {
	binary, err := os.Executable()
	if err != nil {
		return err
	}
	script := fmt.Sprintf("#!/bin/sh\nTSUNE_TEST_ROLE=docker FAKE_DOCKER_STATE=%q FAKE_DOCKER_RUNTIMES=%q FAKE_DOCKER_HARNESSES=%q exec %q \"$@\"\n", state, runtimes, harnesses, binary)
	return os.WriteFile(filepath.Join(bin, "docker"), []byte(script), 0o700)
}

func buildDocker(t *testing.T, data string) (sdk.Executor, Settings) {
	t.Helper()
	runnerConfig := Settings{
		DataDirectory:  data,
		Slots:          1,
		WarmWorkspaces: true,
		Docker: &dockerrunner.Settings{
			Image: "ghcr.io/leonberner/tsune-runner:latest",
			Env:   []string{"ANTHROPIC_API_KEY"},
		},
	}
	executor, err := NewDocker(t.Context(), runnerConfig, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(executor.Close)
	return executor, runnerConfig
}

var runnerTypes = []runnerType{{"local", buildLocal}, {"kubernetes", buildKubernetes}, {"docker", buildDocker}}

func conformanceRequest(steps ...runnerv1.Step) runnerv1.RunRequest {
	return runnerv1.RunRequest{
		RunID: localRun, JobID: "j_1", Pipeline: "default", Repository: "owner/repo", Branch: "tsune/j_0123456789abcdef",
		Vars: map[string]string{"repo": "owner/repo"}, Prompt: "Do the work", Steps: steps,
		TimeoutMillis: time.Minute.Milliseconds(), GitName: "bot", GitEmail: "bot@example.test",
	}
}

func cloneStep(remote string) runnerv1.Step {
	return runnerv1.Step{Name: "checkout", Run: fmt.Sprintf("git clone --quiet %q . && git switch --quiet -c \"$TSUNE_BRANCH\"", remote)}
}

type conformanceCase struct {
	name string
	test func(t *testing.T, executor sdk.Executor, remote, data, output string)
}

// The cases of one runner kind run in order, since they share a run ID.
func eachRunner(t *testing.T, cases ...conformanceCase) {
	for _, target := range runnerTypes {
		t.Run(target.name, func(t *testing.T) {
			t.Parallel()
			for _, each := range cases {
				t.Run(each.name, func(t *testing.T) {
					remote := bareRemote(t)
					data := t.TempDir()
					executor, _ := target.build(t, data)
					each.test(t, executor, remote, data, t.TempDir())
				})
			}
		})
	}
}

var placeholder = regexp.MustCompile(`^tsune-placeholder-[0-9a-f]{32}$`)

func keepsTheToken(executor sdk.Executor) bool {
	switch executor.(type) {
	case *Local, *Docker, *Kubernetes:
		return true
	}
	return false
}

func readOutput(t *testing.T, output, name string) string {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(output, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func remoteLog(t *testing.T, remote, branch, format string) string {
	t.Helper()
	command := exec.Command("git", "log", "-1", "--format="+format, branch)
	command.Dir = remote
	out, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git log: %v: %s", err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestConformance(t *testing.T) {
	eachRunner(t,
		conformanceCase{"steps clone, push and report", func(t *testing.T, executor sdk.Executor, remote, data, output string) {
			request := conformanceRequest(
				cloneStep(remote),
				runnerv1.Step{Name: "work", Run: "env > " + output + "/env; cat > " + output + "/prompt; git commit --quiet --allow-empty -m 'conformance run' && git push --quiet origin HEAD"},
				runnerv1.Step{Name: "report", Run: `echo Finished > "$TSUNE_DIR/result.md"`},
			)
			result := executor.Execute(t.Context(), request)
			if result.State != runner.StateSucceeded || result.Report == nil || result.Report.Outcome != runnerv1.OutcomeNoChange || result.Report.Summary != "Finished" {
				t.Fatalf("result = %+v", result)
			}
			if len(result.Stages) != 3 || result.Stages[2].State != runner.StateSucceeded {
				t.Fatalf("stages = %+v", result.Stages)
			}
			if subject := remoteLog(t, remote, request.Branch, "%s %ae"); subject != "conformance run bot@example.test" {
				t.Fatalf("pushed commit = %q", subject)
			}
			if prompt := readOutput(t, output, "prompt"); prompt != "Do the work" {
				t.Fatalf("prompt = %q", prompt)
			}
			environment := readOutput(t, output, "env")
			token := "GH_TOKEN=fixture-github"
			if keepsTheToken(executor) {
				token = "GH_TOKEN=tsune-placeholder-"
			}
			for _, want := range []string{"ANTHROPIC_API_KEY=fixture-anthropic", token, "TSUNE_REPO=owner/repo"} {
				if !strings.Contains(environment, want) {
					t.Fatalf("missing %s in:\n%s", want, environment)
				}
			}
			for _, unwanted := range []string{"must-not-leak"} {
				if strings.Contains(environment, unwanted) {
					t.Fatalf("%s reached the step:\n%s", unwanted, environment)
				}
			}
			if events, err := os.ReadFile(filepath.Join(data, "runs", request.RunID, "events.jsonl")); err != nil || len(events) == 0 {
				t.Fatalf("events = %q, err = %v", events, err)
			}
		}},

		conformanceCase{"a run's own token reaches its steps and no file", func(t *testing.T, executor sdk.Executor, _, data, output string) {
			const token = "run-token-6b1d0c9e"
			holds := func(got string) bool { return got == token }
			if keepsTheToken(executor) {
				holds = func(got string) bool { return placeholder.MatchString(got) }
			}
			started, release := filepath.Join(output, "started"), filepath.Join(output, "release")
			request := conformanceRequest(runnerv1.Step{Name: "use", Run: fmt.Sprintf(`printf %%s "$GH_TOKEN" > %q && while [ ! -f %q ]; do sleep 0.05; done`, started, release)})
			request.ForgeToken = token
			finished := make(chan runnerv1.Completion, 1)
			go func() { finished <- executor.Execute(t.Context(), request) }()
			for deadline := time.Now().Add(30 * time.Second); !holds(readFileOrEmpty(started)); time.Sleep(20 * time.Millisecond) {
				select {
				case result := <-finished:
					t.Fatalf("the run ended before its step got the token: %+v", result)
				default:
				}
				if time.Now().After(deadline) {
					t.Fatalf("the step got GH_TOKEN %q, want the run's own", readFileOrEmpty(started))
				}
			}
			_ = filepath.WalkDir(data, func(path string, entry fs.DirEntry, err error) error {
				if err == nil && entry.Type().IsRegular() && strings.Contains(readFileOrEmpty(path), token) {
					t.Errorf("%s holds the run's token", path)
				}
				return nil
			})
			if err := os.WriteFile(release, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			select {
			case result := <-finished:
				if result.State != runner.StateSucceeded {
					t.Fatalf("result = %+v", result)
				}
			case <-time.After(30 * time.Second):
				t.Fatal("run did not finish after release")
			}
			if _, err := os.Stat(filepath.Join(data, "work", request.RunID)); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("the run left its work directory: %v", err)
			}
		}},

		conformanceCase{"a gate pauses the run and its result comes back whole", func(t *testing.T, executor sdk.Executor, remote, _, _ string) {
			request := conformanceRequest(
				cloneStep(remote),
				runnerv1.Step{Name: "staging", Run: `test "$TSUNE_PARENT_JOB_ID" = j_parent && printf 'all smoke tests passed\n' > "$TSUNE_DIR/smoke.md"`},
				runnerv1.Step{Name: "notify", Trigger: &runnerv1.Trigger{Pipeline: "audit", Vars: map[string]string{"env": "staging"}}},
				runnerv1.Step{Name: "approve-prod", Gate: &runnerv1.Gate{Message: "Promote to production?", Details: "smoke.md"}},
				runnerv1.Step{Name: "prod", Run: "exit 99"},
			)
			request.ParentJobID = "j_parent"
			result := executor.Execute(t.Context(), request)
			if result.State != runner.StateWaiting || result.GateStep != "approve-prod" || result.GateDetails != "all smoke tests passed" {
				t.Fatalf("result = %+v", result)
			}
			if len(result.Triggers) != 1 || result.Triggers[0].Step != "notify" || result.Triggers[0].Pipeline != "audit" || result.Triggers[0].Vars["env"] != "staging" {
				t.Fatalf("triggers = %+v", result.Triggers)
			}
			if checkpoint := result.Checkpoint; checkpoint == nil || checkpoint.HeadSHA == "" || checkpoint.BaseSHA == "" || checkpoint.ControlFiles["smoke.md"] != "all smoke tests passed\n" {
				t.Fatalf("checkpoint = %+v", result.Checkpoint)
			}
			if stages := result.Stages; len(stages) != 5 || stages[3].Kind != "gate" || stages[3].State != runnerv1.StageWaiting || stages[4].State != runnerv1.StageSkipped {
				t.Fatalf("stages = %+v", result.Stages)
			}
		}},

		conformanceCase{"failing step", func(t *testing.T, executor sdk.Executor, _, _, _ string) {
			result := executor.Execute(t.Context(), conformanceRequest(
				runnerv1.Step{Name: "work", Run: "echo broken >&2; exit 3"},
				runnerv1.Step{Name: "after", Run: "true"},
			))
			if result.State != runner.StateFailed || !strings.HasPrefix(result.Error, "step work: ") || result.Report != nil {
				t.Fatalf("result = %+v", result)
			}
		}},

		conformanceCase{"cancel", func(t *testing.T, executor sdk.Executor, _, _, output string) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			finished := make(chan runnerv1.Completion, 1)
			go func() {
				finished <- executor.Execute(ctx, conformanceRequest(runnerv1.Step{Name: "wait", Run: "echo $$ > " + output + "/pid; exec sleep 120"}))
			}()
			pidPath := filepath.Join(output, "pid")
			for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(10 * time.Millisecond) {
				if body, err := os.ReadFile(pidPath); err == nil && len(strings.TrimSpace(string(body))) > 0 {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("the step never started")
				}
			}
			cancel()
			var result runnerv1.Completion
			select {
			case result = <-finished:
			case <-time.After(30 * time.Second):
				t.Fatal("run did not stop")
			}
			if result.State != runner.StateCancelled {
				t.Fatalf("result = %+v", result)
			}
			pid, _ := strconv.Atoi(strings.TrimSpace(readOutput(t, output, "pid")))
			for deadline := time.Now().Add(10 * time.Second); syscall.Kill(pid, 0) == nil; time.Sleep(10 * time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatalf("step process %d is still running", pid)
				}
			}
		}},

		conformanceCase{"timeout", func(t *testing.T, executor sdk.Executor, _, _, _ string) {
			request := conformanceRequest(runnerv1.Step{Name: "wait", Run: "sleep 120"})
			request.TimeoutMillis = (3 * time.Second).Milliseconds()
			result := executor.Execute(t.Context(), request)
			if result.State != runner.StateTimedOut || result.Report != nil {
				t.Fatalf("result = %+v", result)
			}
		}},

		conformanceCase{"out of time before the run could start", func(t *testing.T, executor sdk.Executor, _, _, _ string) {
			ctx, cancel := context.WithDeadline(t.Context(), time.Now())
			defer cancel()
			request := conformanceRequest(runnerv1.Step{Name: "work", Run: "true"})
			request.Vars = map[string]string{"Not-A-Var": "x"}
			result := executor.Execute(ctx, request)
			if result.State != runner.StateTimedOut || result.Error == "" || len(result.Stages) != 0 {
				t.Fatalf("result = %+v", result)
			}
		}},

		conformanceCase{"two runs with a new warm key build it once", func(t *testing.T, executor sdk.Executor, _, _, output string) {
			if !keepsWarmWorkspaces(executor) {
				t.Skip("this runner keeps no warm workspaces")
			}
			results := make(chan runnerv1.Completion, 2)
			for index := range 2 {
				request := conformanceRequest(runnerv1.Step{Name: "use", Run: "test -f ready"})
				request.RunID = fmt.Sprintf("run_%024x", index+1)
				request.Repository, request.Vars = "", nil
				request.Warm = &runnerv1.Warm{Key: strings.Repeat("c", 64), Run: fmt.Sprintf("echo built >> %q; sleep 1; touch ready", filepath.Join(output, "builds"))}
				go func() { results <- executor.Execute(t.Context(), request) }()
			}
			var outcomes []string
			for range 2 {
				result := <-results
				if result.State != runner.StateSucceeded {
					t.Fatalf("result = %+v", result)
				}
				outcomes = append(outcomes, string(result.Warm))
			}
			if slices.Sort(outcomes); !slices.Equal(outcomes, []string{"built", "hit"}) {
				t.Fatalf("the runs started %q, want one built and one hit", outcomes)
			}
			if builds := readOutput(t, output, "builds"); builds != "built\n" {
				t.Fatalf("the setup ran %d times", strings.Count(builds, "\n"))
			}
		}},

		conformanceCase{"live progress", func(t *testing.T, executor sdk.Executor, _, data, output string) {
			request := conformanceRequest(
				runnerv1.Step{Name: "build", Run: fmt.Sprintf("printf '→ building workspace\\n'; : > %q; while [ ! -f %q ]; do sleep 0.05; done; printf '→ build done\\n'", filepath.Join(output, "started"), filepath.Join(output, "release"))},
				runnerv1.Step{Name: "verify", Run: "printf '→ running checks\\n'"},
			)
			spool := filepath.Join(data, "runs", request.RunID, "events.jsonl")
			finished := make(chan runnerv1.Completion, 1)
			go func() { finished <- executor.Execute(t.Context(), request) }()
			release := func() {
				if err := os.WriteFile(filepath.Join(output, "release"), nil, 0o600); err != nil {
					t.Error(err)
				}
			}
			defer release()

			hasLiveEvents := func() bool {
				var sawStep, sawAction bool
				for _, event := range spooled(t, spool) {
					sawStep = sawStep || event.Type == "step.started" && event.Message == "name=build"
					sawAction = sawAction || strings.Contains(output64(event), "→ building workspace")
				}
				return sawStep && sawAction
			}
			for deadline := time.Now().Add(30 * time.Second); !hasLiveEvents(); time.Sleep(20 * time.Millisecond) {
				select {
				case result := <-finished:
					t.Fatalf("run finished before its live events reached the spool: %+v", result)
				default:
				}
				if time.Now().After(deadline) {
					t.Fatalf("no live progress in the spool while the run was in progress; spooled = %+v", spooled(t, spool))
				}
			}

			release()
			var result runnerv1.Completion
			select {
			case result = <-finished:
			case <-time.After(30 * time.Second):
				t.Fatal("run did not finish after release")
			}
			if result.State != runner.StateSucceeded {
				t.Fatalf("result = %+v", result)
			}
			var sawVerify, sawDone, sawChecks bool
			for i, event := range spooled(t, spool) {
				if event.Sequence != int64(i+1) {
					t.Fatalf("event %d has sequence %d", i+1, event.Sequence)
				}
				sawVerify = sawVerify || event.Type == "step.started" && event.Message == "name=verify"
				sawDone = sawDone || strings.Contains(output64(event), "→ build done")
				sawChecks = sawChecks || strings.Contains(output64(event), "→ running checks")
			}
			if !sawVerify || !sawDone || !sawChecks {
				t.Fatalf("missing trailing events: verify=%v buildDone=%v checks=%v", sawVerify, sawDone, sawChecks)
			}
		}},
	)
}

func readFileOrEmpty(path string) string {
	body, _ := os.ReadFile(path)
	return string(body)
}

func spooled(t *testing.T, path string) []runnerv1.RunEvent {
	t.Helper()
	body, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var events []runnerv1.RunEvent
	for line := range strings.Lines(string(body)) {
		if !strings.HasSuffix(line, "\n") {
			break
		}
		var event runnerv1.RunEvent
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatalf("spool line %q: %v", line, err)
		}
		events = append(events, event)
	}
	return events
}

func output64(event runnerv1.RunEvent) string {
	if event.Type != "process.output" || event.Encoding != "base64" {
		return ""
	}
	decoded, _ := base64.StdEncoding.DecodeString(event.Data)
	return string(decoded)
}
