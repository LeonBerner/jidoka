package agentrunner

import (
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	"github.com/LeonBerner/tsune/internal/dockerrunner"
	"github.com/LeonBerner/tsune/internal/kuberunner"
	"github.com/LeonBerner/tsune/internal/runner"
	"github.com/LeonBerner/tsune/internal/strictyaml"
)

const runnerBase = "control_plane: http://10.0.0.5:7331\ntoken_file: runner.token\n"

func writeTestFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func completeBody(t *testing.T, body string) (Settings, string, error) {
	t.Helper()
	directory := t.TempDir()
	path := filepath.Join(directory, "runner.yaml")
	writeTestFile(t, path, body)
	var settings Settings
	if err := strictyaml.DecodeFile(path, &settings); err != nil {
		return Settings{}, directory, err
	}
	settings, err := settings.Complete(directory)
	return settings, directory, err
}

func TestSettingsResolvePathsAndListHarnesses(t *testing.T) {
	runner, directory, err := completeBody(t, runnerBase+`data_directory: data
slots: 2
env: [ANTHROPIC_API_KEY, OPENAI_API_KEY]

kubernetes:
  kubeconfig: cluster/config
  secret: agent-credentials
  allowed_hosts: [proxy.golang.org]
`)
	if err != nil {
		t.Fatal(err)
	}
	if runner.TokenFile != filepath.Join(directory, "runner.token") || runner.DataDirectory != filepath.Join(directory, "data") || runner.Slots != 2 {
		t.Fatalf("runner = %+v", runner)
	}
	if runner.Kubernetes.Kubeconfig != filepath.Join(directory, "cluster", "config") || runner.Kubernetes.Secret != "agent-credentials" || runner.Kubernetes.AllowedHosts[0] != "proxy.golang.org" {
		t.Fatalf("kubernetes = %+v", runner.Kubernetes)
	}
	if runner.Kind() != "kubernetes" || runner.Local() || (Settings{}).Kind() != "local" || !(Settings{}).Local() {
		t.Fatalf("kind = %q", runner.Kind())
	}
	if got := strings.Join(runner.Harnesses(), ",") + " " + strings.Join(runner.Env, ","); got != "steps ANTHROPIC_API_KEY,OPENAI_API_KEY" {
		t.Fatalf("harnesses = %q", got)
	}
}

func TestCompletedSettingsStayTheSameWhenTheRulesRunAgain(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	const credentials = "credentials:\n  - {name: A_KEY, hosts: [\" API.example.com\", b.example.com]KEYFILE}\n"
	withFile := strings.Replace(credentials, "KEYFILE", ", file: a.key", 1)
	for name, test := range map[string]struct{ host, body string }{
		"local":      {"linux", withFile + "env: [B_KEY]\nlabels: [GPU, arm]\nacp: [opencode]\nstep_users: [nobody]\nwarm_workspaces: true\nsandbox:\n  enabled: true\n  read: [\"~/tools\", data/../data]\n  write: [out]\n"},
		"login":      {"darwin", "login:\n  copy: [./.claude/skills, .claude/skills]\nsandbox: {enabled: true}\n"},
		"docker":     {"linux", withFile + "docker:\n  image: \" img:latest \"\n  env: [C_KEY]\n  harnesses: [codex, \" claude\", codex]\n"},
		"kubernetes": {"linux", strings.Replace(credentials, "KEYFILE", "", 1) + "kubernetes:\n  kubeconfig: cluster/config\n  secret: s\n"},
	} {
		t.Run(name, func(t *testing.T) {
			onHost(t, test.host)
			once, directory, err := completeBody(t, runnerBase+test.body)
			if err != nil {
				t.Fatal(err)
			}
			if twice, err := once.Complete(directory); err != nil || !reflect.DeepEqual(twice, once) {
				t.Errorf("Complete again = %+v, %v, want %+v", twice, err, once)
			}
			if twice, err := once.completeSteps(""); err != nil || !reflect.DeepEqual(twice, once) {
				t.Errorf("completeSteps again = %+v, %v, want %+v", twice, err, once)
			}
		})
	}
}

func TestARunnerRefusesSettingsThatNoFileCouldGive(t *testing.T) {
	t.Setenv("TSUNE_PROXY_SECRET", "a secret")
	t.Setenv("A_KEY", "a key")
	hosts := []string{"api.example.com"}
	for want, settings := range map[string]Settings{
		"TSUNE_PROXY_SECRET proves a request came through the proxy": {Env: []string{"TSUNE_PROXY_SECRET"}},
		"credentials: Tsune sets GH_TOKEN itself":                    {Credentials: []runner.Credential{{Name: "GH_TOKEN", Hosts: hosts}}},
		"credentials: A_KEY is in env too":                           {Env: []string{"A_KEY"}, Credentials: []runner.Credential{{Name: "A_KEY", Hosts: hosts}}},
	} {
		settings.DataDirectory, settings.Slots = t.TempDir(), 1
		_, local := NewLocal(settings, io.Discard)
		settings.Docker = &dockerrunner.Settings{Image: "img:latest"}
		_, docker := NewDocker(t.Context(), settings, io.Discard)
		settings.Docker, settings.Kubernetes = nil, &kuberunner.Settings{Context: "c", Namespace: "n", Image: "example.test/runner@sha256:" + strings.Repeat("a", 64), Secret: "s", ProxyURL: "http://egress:3128"}
		_, kubernetes := NewKubernetes(settings)
		for name, err := range map[string]error{"NewLocal": local, "NewDocker": docker, "NewKubernetes": kubernetes} {
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("%s = %v, want %q", name, err, want)
			}
		}
	}
	for want, settings := range map[string]Settings{
		"step_users: a step that runs as another user cannot use this user's logins": {StepUsers: []string{"nobody"}, Login: Login{Enabled: true}},
		"of the kind docker (runsc)": {Docker: &dockerrunner.Settings{Image: "img:latest", Runtime: "runsc"}},
		"of the kind kubernetes":     {Kubernetes: &kuberunner.Settings{Secret: "s"}},
		"login.copy: only a sandboxed run has a private home to copy into": {Login: Login{Enabled: true, Copy: []string{".claude"}}},
	} {
		onHost(t, "linux")
		if _, err := NewLocal(settings, io.Discard); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("NewLocal = %v, want %q", err, want)
		}
	}
}

func TestARunnerLeavesTheSettingsOfItsCallerAlone(t *testing.T) {
	given := func() Settings {
		return Settings{
			DataDirectory: "data", Slots: 1,
			Credentials: []runner.Credential{{Name: "A_KEY", Hosts: []string{" API.example.com"}, File: "a.key"}},
			Docker:      &dockerrunner.Settings{Image: " img:latest"},
		}
	}
	settings := given()
	if _, err := settings.completeSteps("/etc/tsune"); err != nil {
		t.Fatal(err)
	}
	if want := given(); !reflect.DeepEqual(settings, want) {
		t.Errorf("settings = %+v, want %+v", settings, want)
	}
}

func TestSettingsDefaultSlotsTokenAndDataDirectory(t *testing.T) {
	runner, directory, err := completeBody(t, "control_plane: http://10.0.0.5:7331\n")
	if err != nil {
		t.Fatal(err)
	}
	if runner.Slots != 1 || runner.DataDirectory != filepath.Join(directory, "state", "runner") || runner.TokenFile != filepath.Join(directory, "state", "runner.token") {
		t.Fatalf("runner = %+v", runner)
	}
}

func TestSettingsDefaultControlPlaneIsTheServerOfThisMachine(t *testing.T) {
	runner, _, err := completeBody(t, "slots: 2\n")
	if err != nil || runner.ControlPlane != "http://127.0.0.1:7331" {
		t.Fatalf("control plane = %q, err = %v", runner.ControlPlane, err)
	}
}

func TestRunnerTokenReadsTrimmedFile(t *testing.T) {
	runner, directory, err := completeBody(t, runnerBase+"login: true\n")
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(directory, "runner.token"), " secret-token\n")
	token, err := runner.Token()
	if err != nil || token != "secret-token" {
		t.Fatalf("token = %q, err = %v", token, err)
	}
}

func TestSettingsNameOldKeys(t *testing.T) {
	for _, test := range []struct{ body, key string }{
		{runnerBase + "executors:\n  codex:\n    command: [codex]\n", "executors"},
		{runnerBase + "repositories:\n  app:\n    path: /srv/app\n", "repositories"},
		{runnerBase + "name: worker\n", "name on line 3"},
		{runnerBase + "kubernetes:\n  auth_secret: old\n", "auth_secret on line 4"},
		{runnerBase + "docker:\n  image: img:latest\n  proxy_url: http://egress:3128\n", "proxy_url"},
		{runnerBase + "step_user: nobody\n", "step_user on line 3"},
	} {
		if _, _, err := completeBody(t, test.body); err == nil || !strings.Contains(err.Error(), "unknown key "+test.key) {
			t.Fatalf("%q: error = %v", test.body, err)
		}
	}
}

func TestSettingsRejectInvalidConfiguration(t *testing.T) {
	for _, test := range []struct{ body, want string }{
		{"control_plane: 10.0.0.5:7331\ntoken_file: t\n", "control_plane"},
		{"control_plane: https:///tsune\ntoken_file: t\n", "control_plane"},
		{"control_plane: https://user@10.0.0.5:7331\ntoken_file: t\n", "control_plane"},
		{runnerBase + "slots: -1\n", "slots"},
		{runnerBase + "env: [BAD=NAME]\n", "invalid environment variable"},
		{runnerBase + "login: true\nkubernetes:\n  secret: s\n", "do not support login"},
		{runnerBase + "login: true\ndocker:\n  image: ghcr.io/leonberner/tsune-runner:latest\n", "do not support login"},
		{runnerBase + "kubernetes:\n  secret: s\ndocker:\n  image: ghcr.io/leonberner/tsune-runner:latest\n", "configure only one of docker and kubernetes"},
		{runnerBase + "env: [ANTHROPIC_API_KEY, TSUNE_PROXY_SECRET]\n", "TSUNE_PROXY_SECRET proves a request came through the proxy"},
		{runnerBase + "env: [ANTHROPIC_API_KEY]\ndocker:\n  image: img:latest\n  env: [TSUNE_PROXY_SECRET]\n", "TSUNE_PROXY_SECRET proves a request came through the proxy"},
		{runnerBase + "docker: {}\n", "image is required"},
		{runnerBase + "docker:\n  image: --evil\n", "invalid image"},
		{runnerBase + "docker:\n  image: img:latest\n  runtime: --bad\n", "invalid runtime"},
		{runnerBase + "docker:\n  image: img:latest\n  network: \"bad net\"\n", "invalid network"},
		{runnerBase + "docker:\n  image: img:latest\n  allowed_hosts: [\"https://github.com\"]\n", "allowed_hosts entry"},
		{runnerBase + "env: [A_KEY]\ncredentials:\n  - {name: A_KEY, hosts: [api.example.com]}\n", "A_KEY is in env too"},
		{runnerBase + "docker:\n  image: img:latest\n  env: [A_KEY]\ncredentials:\n  - {name: A_KEY, hosts: [api.example.com]}\n", "A_KEY is in env too"},
		{runnerBase + "credentials:\n  - {name: A_KEY, hosts: [a.example.com]}\n  - {name: A_KEY, hosts: [b.example.com]}\n", "A_KEY is listed twice"},
		{runnerBase + "credentials:\n  - {name: A_KEY}\n", "A_KEY needs hosts"},
		{runnerBase + "credentials:\n  - {name: A_KEY, hosts: [\"*.example.com\"]}\n", "is not a host name"},
		{runnerBase + "credentials:\n  - {name: A-KEY, hosts: [api.example.com]}\n", "invalid environment variable"},
		{runnerBase + "credentials:\n  - {name: GH_TOKEN, hosts: [github.com]}\n", "the forge token already stays with the runner"},
		{runnerBase + "credentials:\n  - {name: A_KEY, hosts: [api.example.com], file: a.key}\nkubernetes:\n  secret: s\n", "remove file"},
		{runnerBase + "credentials:\n  - {name: A_KEY, hosts: [\"api.example.com:8443\"]}\nkubernetes:\n  secret: s\n", "only port 443"},
		{runnerBase + "docker:\n  image: img:latest\n  memory: 4tb\n", "invalid memory limit"},
		{runnerBase + "docker:\n  image: img:latest\n  cpus: -1\n", "cpus must be positive"},
		{runnerBase + "docker:\n  image: img:latest\n  pids_limit: -5\n", "pids_limit must be positive"},
		{runnerBase + "docker:\n  image: img:latest\n  env: [BAD=VAR]\n", "invalid environment variable"},
		{runnerBase + "docker:\n  image: img:latest\n  harnesses: [unknown]\n", `docker.harnesses: harness must be one of agy, claude, codex, pi or acp:<program>, not "unknown"`},
		{runnerBase + "docker:\n  image: img:latest\n  harnesses: [acp]\n", `not "acp"`},
		{runnerBase + "docker:\n  image: img:latest\n  harnesses: [\"acp:bin/opencode\"]\n", `docker.harnesses: the program in "acp:bin/opencode" must be a plain name`},
		{runnerBase + "docker:\n  image: img:latest\n  harnesses: [\"acp:open code\"]\n", `docker.harnesses: the program in "acp:open code" must be a plain name`},
		{runnerBase + "acp: [/usr/local/bin/opencode]\n", `acp: the program in "acp:/usr/local/bin/opencode" must be a plain name`},
		{runnerBase + "acp: [\"opencode acp\"]\n", `acp: the program in "acp:opencode acp" must be a plain name`},
		{runnerBase + "acp: [-opencode]\n", "must be a plain name"},
		{runnerBase + "acp: [opencode]\nkubernetes:\n  secret: s\n", "acp: a runner on kubernetes cannot see what its steps run on"},
		{runnerBase + "acp: [opencode]\ndocker:\n  image: img:latest\n  harnesses: [claude]\n", "acp: a Docker runner with docker.harnesses offers only those"},
		{runnerBase + "warm_workspaces: true\nkubernetes:\n  secret: s\n", "a Kubernetes runner does not support warm workspaces"},
	} {
		if _, _, err := completeBody(t, test.body); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Fatalf("%q: error = %v, want %q", test.body, err, test.want)
		}
	}
}

func TestSettingsDockerDefaultsAndOptions(t *testing.T) {
	runner, _, err := completeBody(t, runnerBase+`docker:
  image: ghcr.io/leonberner/tsune-runner:latest
`)
	if err != nil {
		t.Fatal(err)
	}
	if runner.Kind() != "docker" {
		t.Fatalf("kind = %q, want docker", runner.Kind())
	}
	if runner.Docker.Memory != "4g" || runner.Docker.CPUs != 2 || runner.Docker.PIDsLimit != 512 || runner.Docker.Runtime != "" {
		t.Fatalf("docker defaults = %+v", runner.Docker)
	}

	gvisor, _, err := completeBody(t, runnerBase+`env: [ANTHROPIC_API_KEY]
docker:
  image: ghcr.io/leonberner/tsune-runner:latest
  runtime: runsc
  network: tsune-egress
  allowed_hosts: [registry.example.com]
  memory: 8g
  cpus: 4.5
  pids_limit: 1024
  env: [ANTHROPIC_API_KEY, OPENAI_API_KEY]
  harnesses: [codex, "acp:opencode", claude, codex]
`)
	if err != nil {
		t.Fatal(err)
	}
	if gvisor.Kind() != "docker (runsc)" {
		t.Fatalf("kind = %q, want docker (runsc)", gvisor.Kind())
	}
	if gvisor.Docker.Memory != "8g" || gvisor.Docker.CPUs != 4.5 || gvisor.Docker.PIDsLimit != 1024 || gvisor.Docker.Network != "tsune-egress" || !slices.Equal(gvisor.Docker.AllowedHosts, []string{"registry.example.com"}) {
		t.Fatalf("docker = %+v", gvisor.Docker)
	}
	if got := strings.Join(gvisor.EffectiveEnv(), ","); got != "ANTHROPIC_API_KEY,OPENAI_API_KEY" {
		t.Fatalf("effective env = %q", got)
	}
	if got := strings.Join(gvisor.Docker.Harnesses, ","); got != "acp:opencode,claude,codex" {
		t.Fatalf("harnesses = %q", got)
	}
}

func TestSettingsReadTheACPProgramsTheyOffer(t *testing.T) {
	for _, body := range []string{
		runnerBase + "acp: [opencode, gemini, cursor-agent, agent_2.1]\n",
		runnerBase + "acp: [opencode, gemini, cursor-agent, agent_2.1]\ndocker:\n  image: img:latest\n",
	} {
		runner, _, err := completeBody(t, body)
		if err != nil || strings.Join(runner.ACP, ",") != "opencode,gemini,cursor-agent,agent_2.1" {
			t.Fatalf("%q: acp = %v, err = %v", body, runner.ACP, err)
		}
	}
}

func TestSettingsNormalizeAndValidateLabels(t *testing.T) {
	runner, _, err := completeBody(t, runnerBase+"labels: [\"  MacOS-15 \", gpu, macos-15, x86_64.v2]\n")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(runner.Labels, ","); got != "gpu,macos-15,x86_64.v2" {
		t.Fatalf("labels = %q, want gpu,macos-15,x86_64.v2", got)
	}

	empty, _, err := completeBody(t, runnerBase+"labels: []\n")
	if err != nil {
		t.Fatal(err)
	}
	if len(empty.Labels) != 0 {
		t.Fatalf("empty labels = %v", empty.Labels)
	}

	for _, bad := range []string{
		"labels: [\"\"]\n",
		"labels: [\"   \"]\n",
		"labels: [-leading-dash]\n",
		"labels: [.leading-dot]\n",
		"labels: [_leading_under]\n",
		"labels: [\"has space\"]\n",
		"labels: [\"bad/slash\"]\n",
		"labels: [\"bad,comma\"]\n",
	} {
		if _, _, err := completeBody(t, runnerBase+bad); err == nil || !strings.Contains(err.Error(), "invalid label") {
			t.Fatalf("%q: err = %v, want invalid label", bad, err)
		}
	}
}

func onHost(t *testing.T, name string) {
	t.Helper()
	previous := goos
	goos = name
	t.Cleanup(func() { goos = previous })
}

func TestSettingsCanonicaliseSandboxPaths(t *testing.T) {
	onHost(t, "darwin")
	home := t.TempDir()
	t.Setenv("HOME", home)
	real := filepath.Join(t.TempDir(), "real")
	if err := os.MkdirAll(filepath.Join(real, "cache"), 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	runner, directory, err := completeBody(t, runnerBase+"sandbox:\n  enabled: true\n  read: [\"~/tools\", "+strconv.Quote(link)+"]\n  write: [cache, "+strconv.Quote(filepath.Join(link, "cache", "not", "yet"))+"]\n")
	if err != nil {
		t.Fatal(err)
	}
	canonical := func(path string) string {
		t.Helper()
		resolved, err := filepath.EvalSymlinks(path)
		if err != nil {
			t.Fatal(err)
		}
		return resolved
	}
	realCanonical := canonical(real)
	wantRead := []string{filepath.Join(canonical(home), "tools"), realCanonical}
	wantWrite := []string{filepath.Join(canonical(directory), "cache"), filepath.Join(realCanonical, "cache", "not", "yet")}
	if !runner.Sandbox.Enabled || !slices.Equal(runner.Sandbox.Read, wantRead) || !slices.Equal(runner.Sandbox.Write, wantWrite) {
		t.Fatalf("sandbox = %+v, want read %q write %q", runner.Sandbox, wantRead, wantWrite)
	}
	if runner.Kind() != "local (seatbelt)" || !runner.Local() {
		t.Fatalf("kind = %q, local = %v; want local (seatbelt), true", runner.Kind(), runner.Local())
	}
}

func TestARunnersIsolationFollowsFromWhereItRunsSteps(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, host := range []string{"darwin", "linux"} {
		onHost(t, host)
		for _, test := range []struct {
			body string
			want runnerv1.Isolation
		}{
			{"", runnerv1.IsolationNone},
			{"sandbox:\n  enabled: false\n", runnerv1.IsolationNone},
			{"sandbox:\n  enabled: true\n", runnerv1.IsolationProcess},
			{"docker:\n  image: img:latest\n", runnerv1.IsolationContainer},
			{"docker:\n  image: img:latest\n  runtime: runc\n", runnerv1.IsolationContainer},
			{"docker:\n  image: img:latest\n  runtime: runsc\n", runnerv1.IsolationGVisor},
			{"kubernetes:\n  secret: agent-credentials\n", runnerv1.IsolationGVisor},
		} {
			runner, _, err := completeBody(t, runnerBase+test.body)
			if err != nil {
				t.Fatalf("%s %q: %v", host, test.body, err)
			}
			if got := runner.Isolation(); got != test.want {
				t.Errorf("%s %q: isolation = %v, want %v", host, test.body, got, test.want)
			}
		}
	}
}

func TestSettingsLeaveADisabledSandboxAlone(t *testing.T) {
	onHost(t, "linux")
	runner, _, err := completeBody(t, runnerBase+"sandbox:\n  enabled: false\n  read: [relative]\ndocker:\n  image: img:latest\n")
	if err != nil {
		t.Fatal(err)
	}
	if runner.Sandbox.Enabled || !slices.Equal(runner.Sandbox.Read, []string{"relative"}) {
		t.Fatalf("sandbox = %+v", runner.Sandbox)
	}
	if runner.Kind() != "docker" || runner.Local() {
		t.Fatalf("kind = %q, local = %v; want docker, false", runner.Kind(), runner.Local())
	}
}

func TestSettingsRejectSandboxTheyCannotApply(t *testing.T) {
	const sandbox = "sandbox:\n  enabled: true\n"
	for _, test := range []struct{ host, body, want string }{
		{"darwin", runnerBase + sandbox + "docker:\n  image: img:latest\n", "sandbox: Docker runners"},
		{"darwin", runnerBase + sandbox + "kubernetes:\n  secret: s\n", "sandbox: Kubernetes runners"},
		{"linux", runnerBase + sandbox + "docker:\n  image: img:latest\n", "sandbox: Docker runners"},
		{"freebsd", runnerBase + sandbox, "sandbox: the sandbox needs macOS or Linux, and this host runs freebsd"},
		{"darwin", runnerBase + sandbox + "  write: [\"\"]\n", "sandbox.write: a path is empty"},
		{"linux", runnerBase + sandbox + "  write: [\"\"]\n", "sandbox.write: a path is empty"},
	} {
		onHost(t, test.host)
		if _, _, err := completeBody(t, test.body); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Fatalf("%s %q: error = %v, want %q", test.host, test.body, err, test.want)
		}
	}
}

func TestSettingsReadStepUsers(t *testing.T) {
	onHost(t, "linux")
	t.Setenv("HOME", t.TempDir())
	for _, test := range []struct {
		body      string
		users     []string
		kind      string
		isolation runnerv1.Isolation
	}{
		{"step_users: [nobody]\n", []string{"nobody"}, "local", runnerv1.IsolationNone},
		{"slots: 2\nstep_users: [tsune-step-1, tsune-step-2, tsune-step-3]\n", []string{"tsune-step-1", "tsune-step-2", "tsune-step-3"}, "local", runnerv1.IsolationNone},
		{"step_users: [nobody]\nsandbox:\n  enabled: true\n", []string{"nobody"}, "local (bubblewrap)", runnerv1.IsolationProcess},
	} {
		runner, _, err := completeBody(t, runnerBase+test.body)
		if err != nil {
			t.Fatalf("%q: %v", test.body, err)
		}
		if !slices.Equal(runner.StepUsers, test.users) || runner.Kind() != test.kind || runner.Isolation() != test.isolation {
			t.Fatalf("%q: step users %q, kind %q, isolation %v; want %q, %s, %v", test.body, runner.StepUsers, runner.Kind(), runner.Isolation(), test.users, test.kind, test.isolation)
		}
	}
}

func TestSettingsRejectStepUsersTheyCannotApply(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	const stepUsers = "step_users: [nobody]\n"
	for _, test := range []struct{ host, body, want string }{
		{"linux", stepUsers + "docker:\n  image: img:latest\n", "step_users: only a local runner starts steps as another user, and this runner is docker"},
		{"linux", stepUsers + "kubernetes:\n  secret: s\n", "step_users: only a local runner starts steps as another user, and this runner is kubernetes"},
		{"darwin", stepUsers, "step_users: steps run as another user only on Linux, and this host runs darwin"},
		{"linux", stepUsers + "login: true\n", "step_users: a step that runs as another user cannot use this user's logins"},
		{"linux", stepUsers + "login:\n  copy: [.claude/skills]\nsandbox:\n  enabled: true\n", "step_users: a step that runs as another user cannot use this user's logins"},
	} {
		onHost(t, test.host)
		if _, _, err := completeBody(t, runnerBase+test.body); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Fatalf("%s %q: error = %v, want %q", test.host, test.body, err, test.want)
		}
	}
}
