package config

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

const runnerBase = "control_plane: http://10.0.0.5:7331\ntoken_file: runner.token\n"

func loadRunnerBody(t *testing.T, body string) (Runner, string, error) {
	t.Helper()
	directory := t.TempDir()
	path := filepath.Join(directory, "runner.yaml")
	writeTestFile(t, path, body)
	runner, err := LoadRunner(path)
	return runner, directory, err
}

func TestLoadRunnerResolvesPathsAndListsHarnesses(t *testing.T) {
	runner, directory, err := loadRunnerBody(t, runnerBase+`data_directory: data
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
	if runner.Kind() != "kubernetes" || runner.Local() || (Runner{}).Kind() != "local" || !(Runner{}).Local() {
		t.Fatalf("kind = %q", runner.Kind())
	}
	if got := strings.Join(runner.Harnesses(), ",") + " " + strings.Join(runner.Env, ","); got != "steps ANTHROPIC_API_KEY,OPENAI_API_KEY" {
		t.Fatalf("harnesses = %q", got)
	}
}

func TestLoadRunnerDefaultsSlotsTokenAndDataDirectory(t *testing.T) {
	runner, directory, err := loadRunnerBody(t, "control_plane: http://10.0.0.5:7331\n")
	if err != nil {
		t.Fatal(err)
	}
	if runner.Slots != 1 || runner.DataDirectory != filepath.Join(directory, ".jidoka", "runner") || runner.TokenFile != filepath.Join(directory, ".jidoka", "runner.token") {
		t.Fatalf("runner = %+v", runner)
	}
}

func TestRunnerTokenReadsTrimmedFile(t *testing.T) {
	runner, directory, err := loadRunnerBody(t, runnerBase+"login: true\n")
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(directory, "runner.token"), " secret-token\n")
	token, err := runner.Token()
	if err != nil || token != "secret-token" {
		t.Fatalf("token = %q, err = %v", token, err)
	}
}

func TestLoadRunnerNamesOldKeys(t *testing.T) {
	for _, test := range []struct{ body, key string }{
		{runnerBase + "executors:\n  codex:\n    command: [codex]\n", "executors"},
		{runnerBase + "repositories:\n  app:\n    path: /srv/app\n", "repositories"},
		{runnerBase + "name: worker\n", "name on line 3"},
		{runnerBase + "kubernetes:\n  auth_secret: old\n", "auth_secret on line 4"},
		{runnerBase + "docker:\n  image: img:latest\n  proxy_url: http://egress:3128\n", "proxy_url"},
		{runnerBase + "step_user: nobody\n", "step_user on line 3"},
	} {
		if _, _, err := loadRunnerBody(t, test.body); err == nil || !strings.Contains(err.Error(), "unknown key "+test.key) {
			t.Fatalf("%q: error = %v", test.body, err)
		}
	}
}

func TestLoadRunnerRejectsInvalidConfiguration(t *testing.T) {
	for _, test := range []struct{ body, want string }{
		{"token_file: t\n", "control_plane"},
		{"control_plane: 10.0.0.5:7331\ntoken_file: t\n", "control_plane"},
		{runnerBase + "slots: -1\n", "slots"},
		{runnerBase + "env: [BAD=NAME]\n", "invalid environment variable"},
		{runnerBase + "login: true\nkubernetes:\n  secret: s\n", "do not support login"},
		{runnerBase + "login: true\ndocker:\n  image: ghcr.io/leonberner/jidoka-runner:latest\n", "do not support login"},
		{runnerBase + "kubernetes:\n  secret: s\ndocker:\n  image: ghcr.io/leonberner/jidoka-runner:latest\n", "configure only one of docker, kubernetes and e2b"},
		{runnerBase + "e2b:\n  template: jidoka-runner\ndocker:\n  image: ghcr.io/leonberner/jidoka-runner:latest\n", "configure only one of docker, kubernetes and e2b"},
		{runnerBase + "login: true\ne2b:\n  template: jidoka-runner\n", "E2B runners do not support login"},
		{runnerBase + "env: [ANTHROPIC_API_KEY, E2B_API_KEY]\ne2b:\n  template: jidoka-runner\n", "E2B_API_KEY stays with the runner"},
		{runnerBase + "env: [ANTHROPIC_API_KEY, JIDOKA_PROXY_SECRET]\n", "JIDOKA_PROXY_SECRET proves a request came through the proxy"},
		{runnerBase + "env: [ANTHROPIC_API_KEY]\ndocker:\n  image: img:latest\n  env: [JIDOKA_PROXY_SECRET]\n", "JIDOKA_PROXY_SECRET proves a request came through the proxy"},
		{runnerBase + "e2b: {}\n", "e2b: template is required"},
		{runnerBase + "e2b:\n  template: --evil\n", "invalid template"},
		{runnerBase + "e2b:\n  template: jidoka-runner\n  api_url: http://api.e2b.app\n", "api_url"},
		{runnerBase + "e2b:\n  template: jidoka-runner\n  sandbox_url: ftp://127.0.0.1\n", "sandbox_url"},
		{runnerBase + "e2b:\n  template: jidoka-runner\n  allowed_hosts: [\"github.com/owner\"]\n", "allowed_hosts entry"},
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
		{runnerBase + "credentials:\n  - {name: A_KEY, hosts: [api.example.com]}\ne2b:\n  template: t\n", "an E2B runner cannot keep credentials"},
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
		{runnerBase + "acp: [opencode]\ne2b:\n  template: jidoka-runner\n", "acp: a runner on e2b cannot see what its steps run on"},
		{runnerBase + "acp: [opencode]\ndocker:\n  image: img:latest\n  harnesses: [claude]\n", "acp: a Docker runner with docker.harnesses offers only those"},
		{runnerBase + "warm_workspaces: true\nkubernetes:\n  secret: s\n", "warm_workspaces: only local and Docker runners keep warm workspaces, and this runner is kubernetes"},
		{runnerBase + "warm_workspaces: true\ne2b:\n  template: jidoka-runner\n", "warm_workspaces: only local and Docker runners keep warm workspaces, and this runner is e2b"},
	} {
		if _, _, err := loadRunnerBody(t, test.body); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Fatalf("%q: error = %v, want %q", test.body, err, test.want)
		}
	}
}

func TestLoadRunnerDockerDefaultsAndOptions(t *testing.T) {
	runner, _, err := loadRunnerBody(t, runnerBase+`docker:
  image: ghcr.io/leonberner/jidoka-runner:latest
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

	gvisor, _, err := loadRunnerBody(t, runnerBase+`env: [ANTHROPIC_API_KEY]
docker:
  image: ghcr.io/leonberner/jidoka-runner:latest
  runtime: runsc
  network: jidoka-egress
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
	if gvisor.Docker.Memory != "8g" || gvisor.Docker.CPUs != 4.5 || gvisor.Docker.PIDsLimit != 1024 || gvisor.Docker.Network != "jidoka-egress" || !slices.Equal(gvisor.Docker.AllowedHosts, []string{"registry.example.com"}) {
		t.Fatalf("docker = %+v", gvisor.Docker)
	}
	if got := strings.Join(gvisor.EffectiveEnv(), ","); got != "ANTHROPIC_API_KEY,OPENAI_API_KEY" {
		t.Fatalf("effective env = %q", got)
	}
	if got := strings.Join(gvisor.Docker.Harnesses, ","); got != "acp:opencode,claude,codex" {
		t.Fatalf("harnesses = %q", got)
	}
}

// A runner lists the programs that speak ACP by the plain names it finds on
// PATH.
func TestLoadRunnerReadsTheACPProgramsItOffers(t *testing.T) {
	for _, body := range []string{
		runnerBase + "acp: [opencode, gemini, cursor-agent, agent_2.1]\n",
		runnerBase + "acp: [opencode, gemini, cursor-agent, agent_2.1]\ndocker:\n  image: img:latest\n",
	} {
		runner, _, err := loadRunnerBody(t, body)
		if err != nil || strings.Join(runner.ACP, ",") != "opencode,gemini,cursor-agent,agent_2.1" {
			t.Fatalf("%q: acp = %v, err = %v", body, runner.ACP, err)
		}
	}
}

func TestLoadRunnerE2BDefaultsAndOptions(t *testing.T) {
	runner, _, err := loadRunnerBody(t, runnerBase+"env: [ANTHROPIC_API_KEY]\ne2b:\n  template: jidoka-runner\n")
	if err != nil {
		t.Fatal(err)
	}
	if runner.Kind() != "e2b" || runner.Local() {
		t.Fatalf("kind = %q, local = %v; want e2b, false", runner.Kind(), runner.Local())
	}
	if e2b := runner.E2B; e2b.Template != "jidoka-runner" || e2b.APIURL != "https://api.e2b.app" || e2b.SandboxURL != "https://sandbox.e2b.app" || e2b.AllowedHosts != nil {
		t.Fatalf("e2b = %+v", runner.E2B)
	}

	local, _, err := loadRunnerBody(t, runnerBase+`e2b:
  template: team/jidoka-runner:v2
  api_url: http://127.0.0.1:8080/
  sandbox_url: https://sandbox.example.test
  allowed_hosts: [github.com, "*.githubusercontent.com", api.anthropic.com]
`)
	if err != nil {
		t.Fatal(err)
	}
	if local.E2B.APIURL != "http://127.0.0.1:8080" || local.E2B.SandboxURL != "https://sandbox.example.test" || !slices.Equal(local.E2B.AllowedHosts, []string{"github.com", "*.githubusercontent.com", "api.anthropic.com"}) {
		t.Fatalf("e2b = %+v", local.E2B)
	}
}

func TestLoadRunnerNormalizesAndValidatesLabels(t *testing.T) {
	runner, _, err := loadRunnerBody(t, runnerBase+"labels: [\"  MacOS-15 \", gpu, macos-15, x86_64.v2]\n")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(runner.Labels, ","); got != "gpu,macos-15,x86_64.v2" {
		t.Fatalf("labels = %q, want gpu,macos-15,x86_64.v2", got)
	}

	empty, _, err := loadRunnerBody(t, runnerBase+"labels: []\n")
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
		if _, _, err := loadRunnerBody(t, runnerBase+bad); err == nil || !strings.Contains(err.Error(), "invalid label") {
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

func TestLoadRunnerSandboxCanonicalisesPaths(t *testing.T) {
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
	runner, directory, err := loadRunnerBody(t, runnerBase+"sandbox:\n  enabled: true\n  read: [\"~/tools\", "+strconv.Quote(link)+"]\n  write: [cache, "+strconv.Quote(filepath.Join(link, "cache", "not", "yet"))+"]\n")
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

// A runner's isolation follows from how runner.yaml says it runs steps, so a
// runner cannot claim more than it gives.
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
			{"e2b:\n  template: jidoka-runner\n", runnerv1.IsolationMicroVM},
		} {
			runner, _, err := loadRunnerBody(t, runnerBase+test.body)
			if err != nil {
				t.Fatalf("%s %q: %v", host, test.body, err)
			}
			if got := runner.Isolation(); got != test.want {
				t.Errorf("%s %q: isolation = %v, want %v", host, test.body, got, test.want)
			}
		}
	}
}

// The Runners page names the sandbox that confines a local runner's steps.
func TestASandboxedRunnersKindNamesItsSandbox(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for host, want := range map[string]string{"darwin": "local (seatbelt)", "linux": "local (bubblewrap)"} {
		onHost(t, host)
		runner, _, err := loadRunnerBody(t, runnerBase+"sandbox:\n  enabled: true\n")
		if err != nil {
			t.Fatalf("%s: %v", host, err)
		}
		if runner.Kind() != want || !runner.Local() {
			t.Errorf("%s: kind = %q, local = %v; want %s, true", host, runner.Kind(), runner.Local(), want)
		}
	}
}

func TestLoadRunnerLeavesADisabledSandboxAlone(t *testing.T) {
	onHost(t, "linux")
	runner, _, err := loadRunnerBody(t, runnerBase+"sandbox:\n  enabled: false\n  read: [relative]\ndocker:\n  image: img:latest\n")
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

func TestLoadRunnerRejectsSandboxItCannotApply(t *testing.T) {
	const sandbox = "sandbox:\n  enabled: true\n"
	for _, test := range []struct{ host, body, want string }{
		{"darwin", runnerBase + sandbox + "docker:\n  image: img:latest\n", "sandbox: Docker runners"},
		{"darwin", runnerBase + sandbox + "kubernetes:\n  secret: s\n", "sandbox: Kubernetes runners"},
		{"linux", runnerBase + sandbox + "docker:\n  image: img:latest\n", "sandbox: Docker runners"},
		{"linux", runnerBase + sandbox + "e2b:\n  template: jidoka-runner\n", "sandbox: E2B runners"},
		{"freebsd", runnerBase + sandbox, "sandbox: the sandbox needs macOS or Linux, and this host runs freebsd"},
		{"darwin", runnerBase + sandbox + "  write: [\"\"]\n", "sandbox.write: a path is empty"},
		{"linux", runnerBase + sandbox + "  write: [\"\"]\n", "sandbox.write: a path is empty"},
	} {
		onHost(t, test.host)
		if _, _, err := loadRunnerBody(t, test.body); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Fatalf("%s %q: error = %v, want %q", test.host, test.body, err, test.want)
		}
	}
}

// A local runner on Linux starts its steps as step_users, sandboxed or not,
// and keeps the kind and isolation it has without them. It may name more
// users than it has slots.
func TestLoadRunnerReadsStepUsers(t *testing.T) {
	onHost(t, "linux")
	t.Setenv("HOME", t.TempDir())
	for _, test := range []struct {
		body      string
		users     []string
		kind      string
		isolation runnerv1.Isolation
	}{
		{"step_users: [nobody]\n", []string{"nobody"}, "local", runnerv1.IsolationNone},
		{"slots: 2\nstep_users: [jidoka-step-1, jidoka-step-2, jidoka-step-3]\n", []string{"jidoka-step-1", "jidoka-step-2", "jidoka-step-3"}, "local", runnerv1.IsolationNone},
		{"step_users: [nobody]\nsandbox:\n  enabled: true\n", []string{"nobody"}, "local (bubblewrap)", runnerv1.IsolationProcess},
	} {
		runner, _, err := loadRunnerBody(t, runnerBase+test.body)
		if err != nil {
			t.Fatalf("%q: %v", test.body, err)
		}
		if !slices.Equal(runner.StepUsers, test.users) || runner.Kind() != test.kind || runner.Isolation() != test.isolation {
			t.Fatalf("%q: step users %q, kind %q, isolation %v; want %q, %s, %v", test.body, runner.StepUsers, runner.Kind(), runner.Isolation(), test.users, test.kind, test.isolation)
		}
	}
}

func TestLoadRunnerRejectsStepUsersItCannotApply(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	const stepUsers = "step_users: [nobody]\n"
	for _, test := range []struct{ host, body, want string }{
		{"linux", stepUsers + "docker:\n  image: img:latest\n", "step_users: only a local runner starts steps as another user, and this runner is docker"},
		{"linux", stepUsers + "kubernetes:\n  secret: s\n", "step_users: only a local runner starts steps as another user, and this runner is kubernetes"},
		{"linux", stepUsers + "e2b:\n  template: jidoka-runner\n", "step_users: only a local runner starts steps as another user, and this runner is e2b"},
		{"darwin", stepUsers, "step_users: steps run as another user only on Linux, and this host runs darwin"},
		{"linux", stepUsers + "login: true\n", "step_users: a step that runs as another user cannot use this user's logins"},
		{"linux", stepUsers + "login:\n  copy: [.claude/skills]\nsandbox:\n  enabled: true\n", "step_users: a step that runs as another user cannot use this user's logins"},
	} {
		onHost(t, test.host)
		if _, _, err := loadRunnerBody(t, runnerBase+test.body); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Fatalf("%s %q: error = %v, want %q", test.host, test.body, err, test.want)
		}
	}
}
