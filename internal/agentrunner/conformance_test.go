package agentrunner

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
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

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/dockerrunner"
	"github.com/LeonBerner/jidoka/internal/e2brunner"
	"github.com/LeonBerner/jidoka/internal/egress"
	"github.com/LeonBerner/jidoka/internal/fakee2b"
	"github.com/LeonBerner/jidoka/internal/kuberunner"
	"github.com/LeonBerner/jidoka/internal/runner"
)

// TestMain lets this test binary stand in for kubectl/docker and for the
// sandbox process they or a fake E2B run, so the suite exercises the real
// connectors and sandboxes.
func TestMain(m *testing.M) {
	switch os.Getenv("JIDOKA_TEST_ROLE") {
	case "kubectl":
		os.Exit(fakeKubectl(os.Args[1:]))
	case "sandbox":
		os.Exit(fakeSandbox())
	case "docker":
		os.Exit(fakeDocker(os.Args[1:]))
	case "docker-sandbox":
		os.Exit(fakeDockerSandbox())
	case "e2b-inside":
		os.Exit(fakeE2BInside())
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
	code := m.Run()
	_ = os.RemoveAll(fixtures)
	os.Exit(code)
}

// setUpFixtures gives the whole process what every runner kind runs with: the
// credentials a step may see, one it must not, and a fake kubectl and docker
// first on PATH. A runner kind then needs no environment of its own, so the
// kinds run their suites side by side. Git in the tests' repositories ignores
// the machine's global configuration, so one that signs every commit runs them
// as CI does. It returns the directory to remove.
func setUpFixtures() (string, error) {
	directory, err := os.MkdirTemp("", "jidoka-agentrunner-")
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
	if err := os.WriteFile(filepath.Join(bin, "kubectl"), []byte(fmt.Sprintf("#!/bin/sh\nJIDOKA_TEST_ROLE=kubectl exec %q \"$@\"\n", binary)), 0o700); err != nil {
		return directory, err
	}
	if err := writeFakeDocker(bin, docker, "", "claude,codex"); err != nil {
		return directory, err
	}
	for name, value := range map[string]string{
		"GIT_CONFIG_GLOBAL":    os.DevNull,
		"PATH":                 bin + string(os.PathListSeparator) + os.Getenv("PATH"),
		"GH_TOKEN":             "fixture-github",
		"ANTHROPIC_API_KEY":    "fixture-anthropic",
		"JIDOKA_PARENT_SECRET": "must-not-leak",
		config.E2BAPIKeyEnv:    "fixture-e2b",
	} {
		if err := os.Setenv(name, value); err != nil {
			return directory, err
		}
	}
	return directory, nil
}

// fakeBin is the directory on PATH that holds the fake kubectl and docker.
var fakeBin string

func clusterPath(state, name string) string { return filepath.Join(state, name) }

// exchangePath maps a path inside the Pod to the directory that stands for it.
func exchangePath(state, path string) string {
	return filepath.Join(clusterPath(state, "exchange"), strings.TrimPrefix(path, "/exchange/"))
}

// fakeKubectl answers kubectl as a cluster would. The cluster is the
// directory that --context names, so each test has one of its own.
func fakeKubectl(args []string) int {
	var state string
	for len(args) > 0 && strings.HasPrefix(args[0], "--") {
		if strings.Contains(args[0], "=") {
			args = args[1:]
			continue
		}
		if args[0] == "--context" {
			state = args[1]
		}
		args = args[2:]
	}
	line := strings.Join(args, " ")
	fail := func(message string) int { fmt.Fprintln(os.Stderr, message); return 1 }
	_, gone := os.Stat(clusterPath(state, "deleted"))
	deleted := gone == nil
	switch {
	case strings.HasPrefix(line, "get runtimeclass"), strings.HasPrefix(line, "get networkpolicy"), strings.HasPrefix(line, "get job"):
		fmt.Print(`{}`)
	case strings.HasPrefix(line, "get secret"):
		fmt.Print("secret/agent")
	case strings.HasPrefix(line, "get deployment"):
		fmt.Print(`{"status":{"availableReplicas":1}}`)
	case args[0] == "create":
		if err := startFakeJob(state); err != nil {
			return fail(err.Error())
		}
		fmt.Print("job/created")
	case strings.HasPrefix(line, "get pods"):
		if deleted {
			fmt.Print(`{"items":[]}`)
		} else {
			fmt.Print(`{"items":[{"metadata":{"name":"pod"},"status":{"phase":"Pending","initContainerStatuses":[{"state":{"running":{}}}]}}]}`)
		}
	case strings.HasPrefix(line, "get pod"):
		fmt.Print(`{"status":{"phase":"Running"}}`)
	case args[0] == "logs":
	case strings.Contains(line, "inside receive"):
		if err := kuberunner.Receive(os.Stdin, clusterPath(state, "exchange")); err != nil {
			return fail(err.Error())
		}
	case strings.Contains(line, "-c agent -- jidoka inside token"):
		if err := kuberunner.ReceiveToken(os.Stdin, clusterPath(state, "exchange")); err != nil {
			return fail(err.Error())
		}
	case strings.Contains(line, "-- test -f "):
		if _, err := os.Stat(exchangePath(state, args[len(args)-1])); err != nil {
			return fail("not yet")
		}
	case strings.Contains(line, "-- cat "):
		body, err := os.ReadFile(exchangePath(state, args[len(args)-1]))
		if err != nil {
			return fail(err.Error())
		}
		_, _ = os.Stdout.Write(body)
	case strings.Contains(line, "-- tail -c +"):
		start, err := strconv.ParseInt(strings.TrimPrefix(args[len(args)-2], "+"), 10, 64)
		if err != nil || start < 1 {
			return fail("bad tail offset")
		}
		body, err := os.ReadFile(exchangePath(state, args[len(args)-1]))
		if err != nil {
			return fail(err.Error())
		}
		if offset := start - 1; offset < int64(len(body)) {
			_, _ = os.Stdout.Write(body[offset:])
		}
	case strings.HasPrefix(line, "delete job"):
		stopFakeJob(state)
		_ = os.WriteFile(clusterPath(state, "deleted"), nil, 0o600)
	default:
		return fail("fake kubectl: unknown call: " + line)
	}
	return 0
}

// startFakeJob reads the manifest and starts the sandbox with what Kubernetes
// would give it. The Secret reaches it only through the manifest's env.
func startFakeJob(state string) error {
	var job struct {
		Spec struct {
			Template struct {
				Spec struct {
					Containers []struct {
						Env []struct {
							Name      string `json:"name"`
							ValueFrom struct {
								SecretKeyRef struct {
									Name string `json:"name"`
									Key  string `json:"key"`
								} `json:"secretKeyRef"`
							} `json:"valueFrom"`
						} `json:"env"`
					} `json:"containers"`
				} `json:"spec"`
			} `json:"template"`
		} `json:"spec"`
	}
	if err := json.NewDecoder(os.Stdin).Decode(&job); err != nil {
		return err
	}
	environment := []string{"JIDOKA_TEST_ROLE=sandbox", "FAKE_KUBE_STATE=" + state, "PATH=" + os.Getenv("PATH")}
	for _, variable := range job.Spec.Template.Spec.Containers[0].Env {
		source := variable.ValueFrom.SecretKeyRef
		if source.Name == "" {
			continue
		}
		body, err := os.ReadFile(clusterPath(state, "secret-"+source.Name))
		if err != nil {
			return err
		}
		for line := range strings.Lines(string(body)) {
			if key, value, _ := strings.Cut(strings.TrimSpace(line), "="); key == source.Key {
				environment = append(environment, variable.Name+"="+value)
			}
		}
	}
	binary, err := os.Executable()
	if err != nil {
		return err
	}
	log, err := os.Create(clusterPath(state, "sandbox.log"))
	if err != nil {
		return err
	}
	sandbox := exec.Command(binary)
	sandbox.Env = environment
	sandbox.Stdout, sandbox.Stderr = log, log
	sandbox.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := sandbox.Start(); err != nil {
		return err
	}
	return os.WriteFile(clusterPath(state, "pid"), []byte(strconv.Itoa(sandbox.Process.Pid)), 0o600)
}

func stopFakeJob(state string) {
	body, err := os.ReadFile(clusterPath(state, "pid"))
	if err != nil {
		return
	}
	pid, _ := strconv.Atoi(string(body))
	_ = syscall.Kill(pid, syscall.SIGTERM)
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if syscall.Kill(pid, 0) != nil {
			return
		}
	}
	_ = syscall.Kill(-pid, syscall.SIGKILL)
}

func fakeSandbox() int {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
	defer stop()
	state := os.Getenv("FAKE_KUBE_STATE")
	exchange := clusterPath(state, "exchange")
	for {
		if _, err := os.Stat(filepath.Join(exchange, "ready")); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	// The init container leaves this empty directory for the workspace.
	if err := os.MkdirAll(clusterPath(state, "source/repository"), 0o700); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	// The cluster's egress proxy.
	proxy, err := egress.NewShared(nil, nil, os.Stderr)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer proxy.Close()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	proxy.Serve(listener)
	err = kuberunner.Inside(ctx, "http://"+listener.Addr().String(), exchange, clusterPath(state, "source/repository"), clusterPath(state, "home"))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

// runnerType builds a runner's executor on data, and returns it with the
// runner.yaml it was built from.
type runnerType struct {
	name  string
	build func(t *testing.T, data string) (Executor, config.Runner)
}

const secretValues = "GH_TOKEN=fixture-github\nANTHROPIC_API_KEY=fixture-anthropic\n"

func buildLocal(t *testing.T, data string) (Executor, config.Runner) {
	t.Helper()
	runnerConfig := config.Runner{DataDirectory: data, Slots: 1, Env: []string{"ANTHROPIC_API_KEY"}, WarmWorkspaces: true}
	local, err := NewLocal(runnerConfig, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(local.Close)
	return local, runnerConfig
}

func buildKubernetes(t *testing.T, data string) (Executor, config.Runner) {
	t.Helper()
	state := t.TempDir()
	for _, directory := range []string{"exchange", "source", "home"} {
		if err := os.MkdirAll(filepath.Join(state, directory), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(state, "secret-jidoka-agent"), []byte(secretValues), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stopFakeJob(state) })
	runnerConfig := config.Runner{DataDirectory: data, Slots: 1, Env: []string{"ANTHROPIC_API_KEY"}, Kubernetes: &config.Kubernetes{Context: state, Namespace: "runners", Image: "example.test/runner@sha256:" + strings.Repeat("a", 64), Secret: "jidoka-agent", ProxyURL: "http://egress:3128"}}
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
	// Remaining args: <image> [cmd...]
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
		"JIDOKA_TEST_ROLE=docker-sandbox",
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

// installFakeDocker puts first on PATH, for one test, a fake docker whose
// daemon reports runtimes and whose image has harnesses. It returns the
// directory that holds its containers.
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

// writeFakeDocker writes bin/docker, a fake docker that keeps its containers in
// state. Its containers carry their runner's ID, as real ones do, so runners
// that share it see only their own.
func writeFakeDocker(bin, state, runtimes, harnesses string) error {
	binary, err := os.Executable()
	if err != nil {
		return err
	}
	script := fmt.Sprintf("#!/bin/sh\nJIDOKA_TEST_ROLE=docker FAKE_DOCKER_STATE=%q FAKE_DOCKER_RUNTIMES=%q FAKE_DOCKER_HARNESSES=%q exec %q \"$@\"\n", state, runtimes, harnesses, binary)
	return os.WriteFile(filepath.Join(bin, "docker"), []byte(script), 0o700)
}

func buildDocker(t *testing.T, data string) (Executor, config.Runner) {
	t.Helper()
	runnerConfig := config.Runner{
		DataDirectory:  data,
		Slots:          1,
		WarmWorkspaces: true,
		Docker: &config.Docker{
			Image: "ghcr.io/leonberner/jidoka-runner:latest",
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

func fakeE2BInside() int {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
	defer stop()
	directory := os.Getenv("FAKE_E2B_DIRECTORY")
	var err error
	switch command := os.Getenv("FAKE_E2B_COMMAND"); command {
	case "inside e2b":
		err = e2brunner.Inside(ctx, directory, os.Stdout)
	case "inside e2b-clone":
		err = e2brunner.Clone(ctx, directory, runner.WarmCloner{})
	case "inside e2b-setup":
		err = e2brunner.SetUp(ctx, directory)
	default:
		err = fmt.Errorf("unknown command %q", command)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

// buildE2B runs each sandbox's process on this machine through a fake E2B,
// which gives it only the environment the connector sends.
func buildE2B(t *testing.T, data string) (Executor, config.Runner) {
	t.Helper()
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	server := fakee2b.New(t, "fixture-e2b", func(root, cmd string, args []string, _ map[string]string) *exec.Cmd {
		if cmd != "jidoka" {
			return nil
		}
		command := exec.Command(binary)
		command.Env = []string{"JIDOKA_TEST_ROLE=e2b-inside", "FAKE_E2B_COMMAND=" + strings.Join(args, " "), "FAKE_E2B_DIRECTORY=" + filepath.Join(root, e2brunner.Directory), "PATH=" + os.Getenv("PATH")}
		return command
	})
	runnerConfig := config.Runner{
		DataDirectory:  data,
		Slots:          1,
		WarmWorkspaces: true,
		Env:            []string{"ANTHROPIC_API_KEY"},
		E2B:            &config.E2B{Template: "jidoka-runner", APIURL: server.APIURL, SandboxURL: server.SandboxURL},
	}
	executor, err := NewE2B(runnerConfig)
	if err != nil {
		t.Fatal(err)
	}
	return executor, runnerConfig
}

var runnerTypes = []runnerType{{"local", buildLocal}, {"kubernetes", buildKubernetes}, {"docker", buildDocker}, {"e2b", buildE2B}}

func conformanceRequest(steps ...runnerv1.Step) runnerv1.RunRequest {
	return runnerv1.RunRequest{
		RunID: localRun, JobID: "j_1", Pipeline: "default", Repository: "owner/repo", Branch: "jidoka/j_0123456789abcdef",
		Vars: map[string]string{"repo": "owner/repo"}, Prompt: "Do the work", Steps: steps,
		TimeoutMillis: time.Minute.Milliseconds(), GitName: "bot", GitEmail: "bot@example.test",
	}
}

// cloneStep clones the fixture remote. Real pipelines clone from GitHub.
func cloneStep(remote string) runnerv1.Step {
	return runnerv1.Step{Name: "checkout", Run: fmt.Sprintf("git clone --quiet %q . && git switch --quiet -c \"$JIDOKA_BRANCH\"", remote)}
}

// conformanceCase is one behavior every executor shows, checked on a fresh
// executor, a bare remote, its data directory and a directory for output.
type conformanceCase struct {
	name string
	test func(t *testing.T, executor Executor, remote, data, output string)
}

// eachRunner checks every case on every runner kind. The kinds run side by
// side, and each runs its cases in order, since they share a run ID.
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

// placeholder is all a step sees of a credential its runner keeps.
var placeholder = regexp.MustCompile(`^jidoka-placeholder-[0-9a-f]{32}$`)

// keepsTheToken reports whether executor keeps the forge token from its
// steps.
func keepsTheToken(executor Executor) bool {
	switch executor.(type) {
	case *Local, *Docker:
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
		conformanceCase{"steps clone, push and report", func(t *testing.T, executor Executor, remote, data, output string) {
			request := conformanceRequest(
				cloneStep(remote),
				runnerv1.Step{Name: "work", Run: "env > " + output + "/env; cat > " + output + "/prompt; git commit --quiet --allow-empty -m 'conformance run' && git push --quiet origin HEAD"},
				runnerv1.Step{Name: "report", Run: `echo Finished > "$JIDOKA_DIR/result.md"`},
			)
			result := executor.Execute(t.Context(), request)
			if result.State != runner.StateSucceeded || result.Report == nil || result.Report.Outcome != runnerv1.OutcomeNoChange || result.Report.Summary != "Finished" {
				t.Fatalf("result = %+v", result)
			}
			if len(result.Stages) != 3 || result.Stages[2].State != string(runner.StateSucceeded) {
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
				token = "GH_TOKEN=jidoka-placeholder-"
			}
			for _, want := range []string{"ANTHROPIC_API_KEY=fixture-anthropic", token, "JIDOKA_REPO=owner/repo"} {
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

		// A run's own token reaches its steps, or a placeholder for it on a
		// runner that keeps the token, and no file in the runner's data
		// directory holds it while the run goes on, request.json included. The
		// run leaves no work directory behind.
		conformanceCase{"a run's own token reaches its steps and no file", func(t *testing.T, executor Executor, _, data, output string) {
			const token = "run-token-6b1d0c9e"
			holds := func(got string) bool { return got == token }
			if keepsTheToken(executor) {
				holds = func(got string) bool { return placeholder.MatchString(got) }
			}
			started, release := filepath.Join(output, "started"), filepath.Join(output, "release")
			request := conformanceRequest(runnerv1.Step{Name: "use", Run: fmt.Sprintf(`printf %%s "$GH_TOKEN" > %q && while [ ! -f %q ]; do sleep 0.05; done`, started, release)})
			request.ForgeToken = token
			finished := make(chan runner.RunResult, 1)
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

		// A gate stops the run, and the whole result comes back through the
		// runner kind: the gate and its details, the triggers before it and
		// the checkpoint.
		conformanceCase{"a gate pauses the run and its result comes back whole", func(t *testing.T, executor Executor, remote, _, _ string) {
			request := conformanceRequest(
				cloneStep(remote),
				runnerv1.Step{Name: "staging", Run: `test "$JIDOKA_PARENT_JOB_ID" = j_parent && printf 'all smoke tests passed\n' > "$JIDOKA_DIR/smoke.md"`},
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

		conformanceCase{"failing step", func(t *testing.T, executor Executor, _, _, _ string) {
			result := executor.Execute(t.Context(), conformanceRequest(
				runnerv1.Step{Name: "work", Run: "echo broken >&2; exit 3"},
				runnerv1.Step{Name: "after", Run: "true"},
			))
			if result.State != runner.StateFailed || !strings.HasPrefix(result.Error, "step work: ") || result.Report != nil {
				t.Fatalf("result = %+v", result)
			}
		}},

		conformanceCase{"clone failure", func(t *testing.T, executor Executor, remote, _, _ string) {
			if err := os.RemoveAll(remote); err != nil {
				t.Fatal(err)
			}
			result := executor.Execute(t.Context(), conformanceRequest(cloneStep(remote)))
			if result.State != runner.StateFailed || !strings.HasPrefix(result.Error, "step checkout: ") {
				t.Fatalf("result = %+v", result)
			}
		}},

		conformanceCase{"cancel", func(t *testing.T, executor Executor, _, _, output string) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			finished := make(chan runner.RunResult, 1)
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
			var result runner.RunResult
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

		conformanceCase{"timeout", func(t *testing.T, executor Executor, _, _, _ string) {
			request := conformanceRequest(runnerv1.Step{Name: "wait", Run: "sleep 120"})
			request.TimeoutMillis = (3 * time.Second).Milliseconds()
			result := executor.Execute(t.Context(), request)
			if result.State != runner.StateTimedOut || result.Report != nil {
				t.Fatalf("result = %+v", result)
			}
		}},

		// Two runs at once with a new key build its warm workspace once. The
		// second waits for the first's build and starts from a copy of it.
		conformanceCase{"two runs with a new warm key build it once", func(t *testing.T, executor Executor, _, _, output string) {
			if !keepsWarmWorkspaces(executor) {
				t.Skip("this runner keeps no warm workspaces")
			}
			results := make(chan runner.RunResult, 2)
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

		// A run's events reach its spool while it runs, which is where the runner
		// SDK sends them from.
		conformanceCase{"live progress", func(t *testing.T, executor Executor, _, data, output string) {
			request := conformanceRequest(
				runnerv1.Step{Name: "build", Run: fmt.Sprintf("printf '→ building workspace\\n'; : > %q; while [ ! -f %q ]; do sleep 0.05; done; printf '→ build done\\n'", filepath.Join(output, "started"), filepath.Join(output, "release"))},
				runnerv1.Step{Name: "verify", Run: "printf '→ running checks\\n'"},
			)
			spool := filepath.Join(data, "runs", request.RunID, "events.jsonl")
			finished := make(chan runner.RunResult, 1)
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
			var result runner.RunResult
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

// readFileOrEmpty is the file at path, or empty when it cannot be read.
func readFileOrEmpty(path string) string {
	body, _ := os.ReadFile(path)
	return string(body)
}

// spooled reads the whole lines of a run's spool.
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

// output64 is the output a process.output event carries, or empty.
func output64(event runnerv1.RunEvent) string {
	if event.Type != "process.output" || event.Encoding != "base64" {
		return ""
	}
	decoded, _ := base64.StdEncoding.DecodeString(event.Data)
	return string(decoded)
}
