package kuberunner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/egress"
	"github.com/LeonBerner/jidoka/internal/runner"
)

const fixtureRun = "run_0123456789abcdef01234567"

func configuration() config.Kubernetes {
	return config.Kubernetes{Context: "test", Namespace: "runners", Image: "example.test/runner@sha256:" + strings.Repeat("a", 64), Secret: "jidoka-agent", ProxyURL: "http://egress:3128"}
}

func fixtureRequest() runnerv1.RunRequest {
	return runnerv1.RunRequest{RunID: fixtureRun, Repository: "owner/repo", Branch: "jidoka/j_1", TimeoutMillis: time.Minute.Milliseconds()}
}

func TestReceiveAcceptsOneBoundedJSONRequest(t *testing.T) {
	directory := t.TempDir()
	if err := Receive(strings.NewReader(`{"run_id":"x"}`), directory); err != nil {
		t.Fatal(err)
	}
	if body, _ := os.ReadFile(filepath.Join(directory, "request.json")); string(body) != `{"run_id":"x"}` {
		t.Fatalf("body = %s", body)
	}
	if _, err := os.Stat(filepath.Join(directory, "ready")); err != nil {
		t.Fatal(err)
	}
	if Receive(strings.NewReader(`{}`), directory) == nil {
		t.Fatal("a second request overwrote the first")
	}
	for name, input := range map[string]string{"not json": "tar bytes", "too large": `"` + strings.Repeat("x", runner.MaxRequestBytes) + `"`} {
		fresh := t.TempDir()
		if Receive(strings.NewReader(input), fresh) == nil {
			t.Fatalf("%s accepted", name)
		}
		if _, err := os.Stat(filepath.Join(fresh, "ready")); err == nil {
			t.Fatalf("%s marked ready", name)
		}
	}
}

func TestReceiveAllowsLargeCheckpointAndRejectsOversize(t *testing.T) {
	t.Run("accepts 4 MiB factory files plus 4 MiB raw checkpoint", func(t *testing.T) {
		req := fixtureRequest()
		req.Files = map[string]string{
			"prompts/large.md": strings.Repeat("f", 4<<20),
		}
		req.ResumeFromStep = "verify"
		req.Checkpoint = &runnerv1.Checkpoint{
			FailedStep: "verify",
			HeadSHA:    strings.Repeat("a", 40),
			BaseRef:    "origin/HEAD",
			BaseSHA:    strings.Repeat("b", 40),
			Patch:      []byte(strings.Repeat("p", 3<<20)),
			Worktree:   []byte(strings.Repeat("w", 1<<20)),
		}
		body, err := json.Marshal(req)
		if err != nil {
			t.Fatal(err)
		}
		if len(body) <= 8<<20 || len(body) > 16<<20 {
			t.Fatalf("expected realistic resumed payload between 8 MiB and 16 MiB, got %d bytes", len(body))
		}
		directory := t.TempDir()
		if err := Receive(strings.NewReader(string(body)), directory); err != nil {
			t.Fatalf("Receive rejected valid %d-byte resumed request: %v", len(body), err)
		}
		got, err := runner.ReadRequest(filepath.Join(directory, "request.json"))
		if err != nil {
			t.Fatalf("ReadRequest failed: %v", err)
		}
		if got.ResumeFromStep != "verify" || len(got.Files["prompts/large.md"]) != 4<<20 {
			t.Fatalf("decoded request files/resume mismatch: resume=%q fileLen=%d", got.ResumeFromStep, len(got.Files["prompts/large.md"]))
		}
		if got.Checkpoint == nil || len(got.Checkpoint.Patch) != 3<<20 || len(got.Checkpoint.Worktree) != 1<<20 {
			t.Fatalf("decoded checkpoint mismatch")
		}
	})

	t.Run("rejects request larger than 16 MiB", func(t *testing.T) {
		directory := t.TempDir()
		oversize := `"` + strings.Repeat("x", 16<<20) + `"`
		if err := Receive(strings.NewReader(oversize), directory); err == nil {
			t.Fatal("expected Receive to reject >16 MiB payload")
		}
		if _, err := os.Stat(filepath.Join(directory, "ready")); err == nil {
			t.Fatal("oversize request marked ready")
		}
	})
}

// keeping is a runner that passes its steps one key of the Secret and keeps
// another from them.
func keeping() Connector {
	return Connector{Config: configuration(), Env: []string{"NPM_TOKEN"}, Credentials: []config.Credential{{Name: "ANTHROPIC_API_KEY", Hosts: []string{"api.anthropic.com", "gateway.example.com"}}}}
}

func TestOnlyTheEgressProxyGetsACredential(t *testing.T) {
	for _, object := range keeping().InstallObjects() {
		if object["kind"] != "Deployment" {
			continue
		}
		text := string(mustJSON(object))
		for _, want := range []string{
			`"--credential=ANTHROPIC_API_KEY"`,
			`{"name":"credentials","secret":{"items":[{"key":"ANTHROPIC_API_KEY","path":"ANTHROPIC_API_KEY"}],"secretName":"jidoka-agent"}}`,
			`{"name":"forge-token","secret":{"items":[{"key":"GH_TOKEN","path":"GH_TOKEN"}],"optional":true,"secretName":"jidoka-agent"}}`,
			`"mountPath":"/credentials"`,
			`"mountPath":"/forge"`,
			`"strategy":{"type":"Recreate"}`,
		} {
			if !strings.Contains(text, want) {
				t.Errorf("the proxy's Deployment misses %s:\n%s", want, text)
			}
		}
		if strings.Contains(text, "NPM_TOKEN") {
			t.Errorf("the proxy gets a key it does not fill in:\n%s", text)
		}
	}
	job := string(mustJSON(keeping().manifest("test-job", 300, warmImage{})))
	if strings.Contains(job, "ANTHROPIC_API_KEY") || strings.Contains(job, "GH_TOKEN") {
		t.Errorf("the Job names a credential the proxy keeps:\n%s", job)
	}
}

// A proxy installed before runner.yaml changed would send a new credential's
// placeholder as it is, and still fill in a removed one. So no run starts.
func TestAProxyWithOtherCredentialsStopsTheRun(t *testing.T) {
	installed := func(c Connector) map[string]any {
		var deployment map[string]any
		for _, object := range c.InstallObjects() {
			if object["kind"] == "Deployment" {
				if err := json.Unmarshal(mustJSON(object), &deployment); err != nil {
					t.Fatal(err)
				}
			}
		}
		return deployment
	}
	if err := keeping().checkProxy(installed(keeping())); err != nil {
		t.Fatal(err)
	}
	for name, old := range map[string]map[string]any{"without it": installed(Connector{Config: configuration()}), "nothing": {}} {
		if err := keeping().checkProxy(old); err == nil || !strings.Contains(err.Error(), "run jidoka kubernetes install again") {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := (Connector{Config: configuration()}).checkProxy(installed(keeping())); err == nil {
		t.Error("a removed credential is still filled in")
	}
}

func TestJobGivesTheSecretOnlyToTheAgentContainer(t *testing.T) {
	object := keeping().manifest("test-job", 300, warmImage{})
	text := string(mustJSON(object))
	for _, forbidden := range []string{"hostPath", "privileged", "hostNetwork", "control_plane", "codex-auth", "/credentials", "readOnly\":true,\"name\":\"source"} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("unexpected in Job: %s", forbidden)
		}
	}
	spec := object["spec"].(map[string]any)
	pod := spec["template"].(map[string]any)["spec"].(map[string]any)
	if pod["runtimeClassName"] != "gvisor" || pod["automountServiceAccountToken"] != false || spec["backoffLimit"] != 0 || pod["restartPolicy"] != "Never" || spec["activeDeadlineSeconds"] != int64(300) {
		t.Fatal("unsafe lifecycle")
	}
	agent := pod["containers"].([]any)[0].(map[string]any)
	fromSecret := map[string]bool{}
	for _, each := range agent["env"].([]any) {
		if variable, ok := each.(map[string]any); ok {
			source := variable["valueFrom"].(map[string]any)["secretKeyRef"].(map[string]any)
			fromSecret[source["key"].(string)] = source["optional"].(bool)
		}
	}
	if agent["envFrom"] != nil || !maps.Equal(fromSecret, map[string]bool{"NPM_TOKEN": false}) {
		t.Fatalf("the agent gets %v from the Secret", fromSecret)
	}
	if init := string(mustJSON(pod["initContainers"])); strings.Contains(init, "secretKeyRef") || strings.Contains(init, "jidoka-agent") {
		t.Fatal("the init container received credentials")
	}
	if !strings.Contains(string(mustJSON(agent["env"])), "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC") {
		t.Fatal("Claude Code can try hosts the proxy blocks")
	}
}

func mustJSON(v any) []byte { b, _ := json.Marshal(v); return b }

func TestInstallAllowsModelsGitHubAndConfiguredHosts(t *testing.T) {
	cfg := configuration()
	cfg.AllowedHosts = []string{"registry.example.test"}
	text := string(mustJSON((Connector{Config: cfg}).InstallObjects()))
	for _, host := range []string{"api.anthropic.com", "storage.googleapis.com", "github.com", "api.github.com", "uploads.github.com", "registry.example.test"} {
		if !strings.Contains(text, host) {
			t.Fatalf("%s is blocked", host)
		}
	}
	if defaults := strings.Join(defaultAllowedHosts, ","); strings.Contains(defaults, "registry.example.test") {
		t.Fatal("configured hosts changed the defaults")
	}
}

func TestInstallAllowsTheHostsOfEachForge(t *testing.T) {
	saved := forgeHosts
	t.Cleanup(func() { forgeHosts = saved })
	forgeHosts = []string{"codeberg.org"}
	allowed := allowedHosts(nil)
	if !slices.Contains(allowed, "codeberg.org") || slices.Contains(allowed, "github.com") {
		t.Fatalf("allowed = %q", allowed)
	}
	forgeHosts = saved
	allowed = allowedHosts([]string{"registry.example.test"})
	for _, host := range []string{"github.com", "api.github.com", "codeload.github.com", "uploads.github.com", "registry.example.test"} {
		if !slices.Contains(allowed, host) {
			t.Fatalf("%s is blocked: %q", host, allowed)
		}
	}
}

// fakeEgress is the cluster's egress proxy, which holds the Secret's GH_TOKEN
// and a model key, and the runs registered with it.
type fakeEgress struct {
	proxy         *egress.Proxy
	registrations []egress.Registration
	ended         []string
	// lost has the proxy forget every run, as a restart does.
	lost bool
}

func (f *fakeEgress) answer(line string, input io.Reader) ([]byte, error) {
	body, _ := io.ReadAll(input)
	if strings.HasSuffix(line, "jidoka kubernetes register") {
		var registrations []egress.Registration
		if err := json.Unmarshal(body, &registrations); err != nil {
			return nil, err
		}
		var authority []byte
		for _, registration := range registrations {
			f.registrations = append(f.registrations, registration)
			var err error
			if authority, err = f.proxy.Register(registration); err != nil {
				return nil, err
			}
		}
		return authority, nil
	}
	var ended []egress.Unregistration
	if err := json.Unmarshal(body, &ended); err != nil {
		return nil, err
	}
	if f.lost {
		return nil, &commandFailure{cause: errors.New("exit status 1"), hint: errUnknownRunLine}
	}
	for _, each := range ended {
		if err := f.proxy.Unregister(each.Password); err != nil {
			return nil, &commandFailure{cause: err, hint: errUnknownRunLine}
		}
		f.ended = append(f.ended, each.Password)
	}
	return nil, nil
}

// open is the number of runs the proxy holds.
func (f *fakeEgress) open() int {
	return len(f.registrations) - len(f.ended)
}

func fakeCluster(c *Connector, deleted *bool, podGone bool, onWait func(context.Context) error) *fakeEgress {
	held := map[string]func() (string, error){
		"GH_TOKEN":          func() (string, error) { return "ghs_secret_token", nil },
		"ANTHROPIC_API_KEY": func() (string, error) { return "sk-ant-secret", nil },
	}
	proxy, err := egress.NewShared(nil, held, io.Discard)
	if err != nil {
		panic(err)
	}
	fake := &fakeEgress{proxy: proxy}
	c.run = func(ctx context.Context, input io.Reader, limit int, args ...string) ([]byte, error) {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		line := strings.Join(args, " ")
		switch {
		case strings.HasPrefix(line, "exec -i deploy/jidoka-egress -c proxy -- jidoka kubernetes "):
			return fake.answer(line, input)
		case strings.HasPrefix(line, "get runtimeclass "), strings.HasPrefix(line, "get networkpolicy "):
			return []byte(`{}`), nil
		case strings.HasPrefix(line, "get secret "):
			if !strings.HasSuffix(line, "-o name") {
				return nil, fmt.Errorf("the runner read the Secret's values: %s", line)
			}
			return []byte("secret/jidoka-agent"), nil
		case strings.HasPrefix(line, "get deployment "):
			return []byte(`{"status":{"availableReplicas":1}}`), nil
		case args[0] == "create":
			_, _ = io.ReadAll(input)
			return []byte("created"), nil
		case strings.HasPrefix(line, "get pods "):
			if *deleted {
				if podGone {
					return []byte(`{"items":[]}`), nil
				}
				return []byte(`{"items":[{}]}`), nil
			}
			return []byte(`{"items":[{"metadata":{"name":"test-pod"},"status":{"initContainerStatuses":[{"name":"prepare","state":{"running":{}}}]}}]}`), nil
		case strings.Contains(line, "test -f /exchange/done"):
			return nil, onWait(ctx)
		case strings.HasPrefix(line, "get pod "):
			return []byte(`{"status":{"phase":"Running"}}`), nil
		case strings.Contains(line, "/exchange/result.json"):
			return []byte(`{"State":"succeeded"}`), nil
		case strings.HasPrefix(line, "delete job "):
			if !strings.Contains(line, "--cascade=foreground") {
				return nil, errors.New("background deletion")
			}
			*deleted = true
			return nil, nil
		case args[0] == "exec" || args[0] == "logs":
			return nil, nil
		}
		return nil, fmt.Errorf("unexpected command %s", line)
	}
	return fake
}

func TestCancellationDeletesTheJobAndWaitsForThePod(t *testing.T) {
	for _, podGone := range []bool{false, true} {
		t.Run(fmt.Sprint(podGone), func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			deleted := false
			c := Connector{Config: configuration()}
			fakeCluster(&c, &deleted, podGone, func(context.Context) error {
				cancel()
				return context.Canceled
			})
			result := c.Execute(ctx, fixtureRequest(), t.TempDir())
			if result.State != runner.StateCancelled || !deleted {
				t.Fatalf("result = %+v, deleted = %v", result, deleted)
			}
			if unconfirmed := strings.Contains(result.Error, "may still be running"); unconfirmed == podGone {
				t.Fatalf("error = %q", result.Error)
			}
		})
	}
}

func TestTransientKubernetesErrorsDoNotEndTheRun(t *testing.T) {
	deleted := false
	c := Connector{Config: configuration()}
	calls := 0
	fakeCluster(&c, &deleted, true, func(context.Context) error {
		calls++
		if calls < 2 {
			return &commandFailure{cause: errors.New("connection reset"), hint: "try again"}
		}
		return nil
	})
	result := c.Execute(t.Context(), fixtureRequest(), t.TempDir())
	if result.State != runner.StateSucceeded || !deleted || result.Error != "" {
		t.Fatalf("result = %+v", result)
	}
}

func TestAFailedPodReportsWhyPreparationStopped(t *testing.T) {
	deleted := false
	c := Connector{Config: configuration()}
	fakeCluster(&c, &deleted, true, func(context.Context) error { return errors.New("no agent container") })
	base := c.run
	c.run = func(ctx context.Context, input io.Reader, limit int, args ...string) ([]byte, error) {
		line := strings.Join(args, " ")
		if strings.HasPrefix(line, "get pod ") {
			return []byte(`{"status":{"phase":"Failed"}}`), nil
		}
		if args[0] == "logs" {
			return []byte("jidoka: sandbox egress isolation is not enforced\n"), nil
		}
		return base(ctx, input, limit, args...)
	}
	result := c.Execute(t.Context(), fixtureRequest(), t.TempDir())
	if result.State != runner.StateFailed || !strings.Contains(result.Error, "egress isolation") {
		t.Fatalf("result = %+v", result)
	}
}

func TestPreflightFailureStartsNothing(t *testing.T) {
	request := fixtureRequest()
	request.RunID = "../escape"
	if result := (Connector{Config: configuration()}).Execute(t.Context(), request, t.TempDir()); result.State != runner.StateFailed {
		t.Fatalf("result = %+v", result)
	}
	if result := (Connector{}).Execute(t.Context(), fixtureRequest(), t.TempDir()); result.State != runner.StateFailed || !strings.Contains(result.Error, "explicit context") {
		t.Fatalf("result = %+v", result)
	}
}

func TestMissingSecretSaysWhatToCreate(t *testing.T) {
	c := Connector{Config: configuration()}
	deleted := false
	fakeCluster(&c, &deleted, true, func(context.Context) error { return nil })
	base := c.run
	c.run = func(ctx context.Context, input io.Reader, limit int, args ...string) ([]byte, error) {
		if args[0] == "get" && args[1] == "secret" {
			return nil, &commandFailure{cause: errors.New("exit 1"), hint: "missing", missing: true}
		}
		return base(ctx, input, limit, args...)
	}
	result := c.Execute(t.Context(), fixtureRequest(), t.TempDir())
	if !strings.Contains(result.Error, "GH_TOKEN") {
		t.Fatalf("result = %+v", result)
	}
}

// The runner registers a run's tokens and keys with the egress proxy before
// its Job starts, and removes them once the Job is gone. The Pod gets
// placeholders and the password that picks them, and no container gets a
// token.
func TestTheRunsTokensReachNoContainerOfThePod(t *testing.T) {
	deleted := false
	c := keeping()
	fake := fakeCluster(&c, &deleted, true, func(context.Context) error { return nil })
	base := c.run
	var seen []string
	var prepared podRequest
	openWhenDeleted := -1
	c.run = func(ctx context.Context, input io.Reader, limit int, args ...string) ([]byte, error) {
		line := strings.Join(args, " ")
		switch {
		case strings.HasSuffix(line, "-c prepare -- jidoka inside receive"):
			body, _ := io.ReadAll(input)
			if err := json.Unmarshal(body, &prepared); err != nil {
				t.Fatal(err)
			}
			seen = append(seen, string(body))
			return nil, nil
		case args[0] == "create" || strings.Contains(line, "jidoka inside access"):
			body, _ := io.ReadAll(input)
			seen = append(seen, line+" "+string(body))
			return base(ctx, strings.NewReader(string(body)), limit, args...)
		case strings.HasPrefix(line, "delete job "):
			openWhenDeleted = fake.open()
		case strings.HasPrefix(line, "get deployment "):
			for _, object := range c.InstallObjects() {
				if object["kind"] == "Deployment" {
					object["status"] = map[string]any{"availableReplicas": 1}
					return mustJSON(object), nil
				}
			}
		}
		return base(ctx, input, limit, args...)
	}
	request := fixtureRequest()
	request.ForgeToken, request.AgentToken = "ghs_run_token", "ghs_agent_token"
	request.Read = []runnerv1.ReadRepository{{Repository: "acme/home", Token: "ghs_read_token"}, {Repository: "acme/docs"}}
	if result := c.Execute(t.Context(), request, t.TempDir()); result.State != runner.StateSucceeded || result.Error != "" {
		t.Fatalf("result = %+v", result)
	}
	for _, each := range seen {
		for _, token := range []string{"ghs_run_token", "ghs_agent_token", "ghs_read_token", "ghs_secret_token", "sk-ant-secret"} {
			if strings.Contains(each, token) {
				t.Fatalf("the Pod got %s: %s", token, each)
			}
		}
	}
	if len(fake.registrations) != 1 {
		t.Fatalf("registrations = %+v", fake.registrations)
	}
	registered := map[string]egress.Registered{}
	for _, each := range fake.registrations[0].Credentials {
		registered[each.Placeholder] = each
	}
	want := map[string]struct{ name, value, host string }{
		prepared.ForgeToken:                                 {"the forge token", "ghs_run_token", "github.com"},
		prepared.AgentToken:                                 {"the agents' forge token", "ghs_agent_token", "github.com"},
		prepared.Read[0].Token:                              {"the token to read acme/home", "ghs_read_token", "github.com"},
		prepared.Read[1].Token:                              {"GH_TOKEN", "", "github.com"},
		prepared.Environment[0][len("ANTHROPIC_API_KEY="):]: {"ANTHROPIC_API_KEY", "", "gateway.example.com"},
	}
	for placeholder, credential := range want {
		got, ok := registered[placeholder]
		if !ok || got.Name != credential.name || got.Value != credential.value || !slices.Contains(got.Hosts, credential.host) {
			t.Errorf("%s is registered as %+v", credential.name, got)
		}
	}
	if len(registered) != len(want) || !strings.HasPrefix(prepared.Environment[0], "ANTHROPIC_API_KEY=jidoka-placeholder-") {
		t.Errorf("registered = %+v, environment = %q", registered, prepared.Environment)
	}
	if password := proxyPassword(prepared.Access); password != fake.registrations[0].Password || !strings.HasPrefix(prepared.Access.Proxy, "http://run:") || !strings.Contains(prepared.Access.Authority, "BEGIN CERTIFICATE") {
		t.Errorf("access = %+v", prepared.Access)
	}
	if openWhenDeleted != 1 || fake.open() != 0 {
		t.Errorf("the run was open %d times when its Job was deleted, and %d times after", openWhenDeleted, fake.open())
	}
}

// A proxy that restarts loses its runs and its certificate, so a run that
// fails after it says why.
func TestARunTheProxyLostSaysSo(t *testing.T) {
	for _, succeeds := range []bool{true, false} {
		deleted := false
		c := Connector{Config: configuration()}
		fake := fakeCluster(&c, &deleted, true, func(context.Context) error { return nil })
		fake.lost = true
		base := c.run
		c.run = func(ctx context.Context, input io.Reader, limit int, args ...string) ([]byte, error) {
			if strings.Contains(strings.Join(args, " "), "/exchange/result.json") && !succeeds {
				return []byte(`{"State":"failed","Error":"git push failed"}`), nil
			}
			return base(ctx, input, limit, args...)
		}
		result := c.Execute(t.Context(), fixtureRequest(), t.TempDir())
		if said := strings.Contains(result.Error, "the egress proxy restarted"); said == succeeds {
			t.Errorf("succeeds = %v: result = %+v", succeeds, result)
		}
	}
}

func TestTheCloneReadsItsAccessAndRemovesIt(t *testing.T) {
	exchange := t.TempDir()
	if err := ReceiveAccess(strings.NewReader(`{"proxy":"http://run:first@egress:3128"}`), exchange); err != nil {
		t.Fatal(err)
	}
	if err := ReceiveAccess(strings.NewReader(`{"proxy":"http://run:second@egress:3128"}`), exchange); err != nil {
		t.Fatal(err)
	}
	access, err := readAccess(t.Context(), exchange)
	if err != nil || proxyPassword(access) != "second" {
		t.Fatalf("access = %+v, err = %v", access, err)
	}
	if entries, _ := os.ReadDir(exchange); len(entries) != 0 {
		t.Fatalf("left in the exchange volume: %v", entries)
	}
	for _, bad := range []string{"not json", `"` + strings.Repeat("x", maxAccess) + `"`} {
		if ReceiveAccess(strings.NewReader(bad), exchange) == nil {
			t.Fatalf("%.20s was accepted", bad)
		}
	}
}

// A pod keeps the GitHub App token it started with. So the connector refuses a
// run that could outlast it before a Job exists, not an hour in.
func TestARunLongerThanItsAppTokenStartsNothing(t *testing.T) {
	c := Connector{Config: configuration()}
	deleted := false
	fakeCluster(&c, &deleted, true, func(context.Context) error { return nil })
	base := c.run
	created := false
	c.run = func(ctx context.Context, input io.Reader, limit int, args ...string) ([]byte, error) {
		if args[0] == "create" {
			created = true
		}
		return base(ctx, input, limit, args...)
	}
	request := fixtureRequest()
	request.ForgeToken = "ghs_run_token"
	request.TimeoutMillis = (90 * time.Minute).Milliseconds()
	result := c.Execute(t.Context(), request, t.TempDir())
	if result.State != runner.StateFailed || !strings.Contains(result.Error, "run timeout of 1h30m0s") || !strings.Contains(result.Error, "1h0m0s") {
		t.Fatalf("result = %+v", result)
	}
	if created {
		t.Fatal("a Job was created")
	}
	// Without a run token the Secret's GH_TOKEN applies, and it has no such limit.
	request.ForgeToken = ""
	if result := c.Execute(t.Context(), request, t.TempDir()); result.State != runner.StateSucceeded {
		t.Fatalf("without a run token: result = %+v", result)
	}
}

// A step can write into its own event log. Only the event that follows the
// last one kept reaches the spool. The control plane refuses a gap for good,
// and the runner SDK stops at a line that is not JSON.
func TestOnlyTheNextEventReachesTheSpool(t *testing.T) {
	first := "{\"sequence\":1,\"type\":\"step.started\",\"message\":\"name=build\"}\n"
	second := "{\"sequence\":2,\"type\":\"step.started\",\"message\":\"name=test\"}\n"
	remote := first + "written by a step\n" + "{\"sequence\":9,\"type\":\"step.started\"}\n" + second
	dataDir := t.TempDir()
	deleted := false
	c := Connector{Config: configuration()}
	fakeCluster(&c, &deleted, true, func(context.Context) error { return nil })
	base := c.run
	c.run = func(ctx context.Context, input io.Reader, limit int, args ...string) ([]byte, error) {
		if strings.Contains(strings.Join(args, " "), "-- tail -c +") {
			var start int
			if _, err := fmt.Sscanf(args[len(args)-2], "+%d", &start); err != nil || start < 1 {
				return nil, fmt.Errorf("bad offset %q", args[len(args)-2])
			}
			return []byte(remote[min(start-1, len(remote)):]), nil
		}
		return base(ctx, input, limit, args...)
	}
	if result := c.Execute(t.Context(), fixtureRequest(), dataDir); result.State != runner.StateSucceeded {
		t.Fatalf("result = %+v", result)
	}
	body, err := os.ReadFile(filepath.Join(dataDir, "runs", fixtureRun, "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != first+second {
		t.Fatalf("spool = %q, want %q", body, first+second)
	}
}

func TestEventTailerIgnoresTransientErrorsAndRespectsMaxLog(t *testing.T) {
	line1 := "{\"sequence\":1,\"type\":\"step.started\",\"message\":\"name=first\"}\n"
	line2 := "{\"sequence\":2,\"type\":\"step.started\",\"message\":\"name=second\"}\n"
	dataDir := t.TempDir()
	localEvents := filepath.Join(dataDir, "runs", fixtureRun, "events.jsonl")
	remoteContent := ""
	deleted := false
	waits := 0
	tailCalls := 0

	c := Connector{Config: configuration()}
	fakeCluster(&c, &deleted, true, func(context.Context) error {
		waits++
		switch waits {
		case 1:
			// events.jsonl does not exist yet
			return errors.New("still running")
		case 2:
			remoteContent = line1
			return errors.New("still running")
		case 3:
			// transient exec error on tail
			return errors.New("still running")
		default:
			remoteContent = line1 + line2
			return nil
		}
	})
	base := c.run
	c.run = func(ctx context.Context, input io.Reader, limit int, args ...string) ([]byte, error) {
		line := strings.Join(args, " ")
		if strings.Contains(line, "-- tail -c +") {
			tailCalls++
			if tailCalls == 1 {
				return nil, errors.New("tail: cannot open: No such file or directory")
			}
			if tailCalls == 3 {
				return nil, &commandFailure{cause: errors.New("connection reset"), hint: "retry"}
			}
			var start int
			_, _ = fmt.Sscanf(args[len(args)-2], "+%d", &start)
			if start-1 >= len(remoteContent) {
				return nil, nil
			}
			return []byte(remoteContent[start-1:]), nil
		}
		return base(ctx, input, limit, args...)
	}

	result := c.Execute(t.Context(), fixtureRequest(), dataDir)
	if result.State != runner.StateSucceeded {
		t.Fatalf("result = %+v", result)
	}
	body, err := os.ReadFile(localEvents)
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != line1+line2 {
		t.Fatalf("events = %q, want %q", string(body), line1+line2)
	}

	calls := 0
	limited := Connector{Config: configuration(), run: func(_ context.Context, _ io.Reader, limit int, _ ...string) ([]byte, error) {
		calls++
		if limit < len(line1) {
			return nil, runner.ErrOutputLimit
		}
		return []byte(line1), nil
	}}
	tailer := limited.newEventTailer("test-pod", fixtureRun, t.TempDir())
	tailer.limit = int64(len(line1))
	tailer.sync(t.Context())
	tailer.sync(t.Context())
	if calls != 1 {
		t.Fatalf("tailer called kubectl %d times after reaching limit, want 1", calls)
	}
}

func TestEventTailerStopsWhenRemoteExceedsLimit(t *testing.T) {
	line1 := "{\"sequence\":1,\"type\":\"step.started\",\"message\":\"name=first\"}\n"
	line2 := "{\"sequence\":2,\"type\":\"step.started\",\"message\":\"name=second\"}\n"

	t.Run("incremental overflow stops polling", func(t *testing.T) {
		dataDir := t.TempDir()
		localEvents := filepath.Join(dataDir, "runs", fixtureRun, "events.jsonl")
		remoteContent := line1
		calls := 0
		c := Connector{Config: configuration(), run: func(_ context.Context, _ io.Reader, limit int, args ...string) ([]byte, error) {
			calls++
			var start int
			if _, err := fmt.Sscanf(args[len(args)-2], "+%d", &start); err != nil || start < 1 {
				return nil, fmt.Errorf("bad offset %q", args[len(args)-2])
			}
			if start-1 >= len(remoteContent) {
				return nil, nil
			}
			out := []byte(remoteContent[start-1:])
			if len(out) > limit {
				return nil, runner.ErrOutputLimit
			}
			return out, nil
		}}

		tailer := c.newEventTailer("test-pod", fixtureRun, dataDir)
		// Allow line1, then overflow remaining bytes when line2 arrives.
		tailer.limit = int64(len(line1) + len(line2)/2)

		tailer.sync(t.Context())
		remoteContent += line2
		tailer.sync(t.Context())
		tailer.sync(t.Context())

		if calls != 2 {
			t.Fatalf("tailer called kubectl %d times, want 2", calls)
		}
		if tailer.offset != tailer.limit {
			t.Fatalf("offset = %d, want %d", tailer.offset, tailer.limit)
		}
		body, err := os.ReadFile(localEvents)
		if err != nil {
			t.Fatal(err)
		}
		if string(body) != line1 {
			t.Fatalf("events = %q, want %q", string(body), line1)
		}
	})

	t.Run("command reports output limit even on nonzero exit or sigpipe", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			script string
		}{
			{
				name:   "nonzero",
				script: "#!/bin/sh\nprintf 'x\\n' >> \"$CALL_LOG\"\nprintf '%s' '{\"sequence\":1,\"type\":\"step.started\"}\n'\nexit 1\n",
			},
			{
				name:   "sigpipe",
				script: "#!/bin/sh\nprintf 'x\\n' >> \"$CALL_LOG\"\ndd if=/dev/zero bs=4096 count=64 2>/dev/null\n",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				bin := t.TempDir()
				callLog := filepath.Join(bin, "calls.log")
				if err := os.WriteFile(filepath.Join(bin, "kubectl"), []byte(tc.script), 0o700); err != nil {
					t.Fatal(err)
				}
				t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
				t.Setenv("CALL_LOG", callLog)

				c := Connector{Config: configuration()}
				_, err := c.command(t.Context(), nil, 16, "exec", "test-pod", "-c", "agent", "--", "tail", "-c", "+1", "/exchange/runtime/runs/x/events.jsonl")
				if !errors.Is(err, runner.ErrOutputLimit) {
					t.Fatalf("command error = %v, want runner.ErrOutputLimit", err)
				}

				// Reset call log and verify eventTailer stops after one overflow.
				if err := os.WriteFile(callLog, nil, 0o600); err != nil {
					t.Fatal(err)
				}
				tailer := c.newEventTailer("test-pod", fixtureRun, t.TempDir())
				tailer.limit = 16
				tailer.sync(t.Context())
				tailer.sync(t.Context())

				raw, err := os.ReadFile(callLog)
				if err != nil {
					t.Fatal(err)
				}
				if got := strings.Count(string(raw), "\n"); got != 1 {
					t.Fatalf("kubectl invoked %d times, want 1", got)
				}
			})
		}
	})
}

// A Secret without a key that env names leaves the container waiting for good,
// so the run says so instead of running into its timeout.
func TestAMissingKeyInTheSecretEndsTheRun(t *testing.T) {
	c := keeping()
	c.run = func(context.Context, io.Reader, int, ...string) ([]byte, error) {
		return []byte(`{"status":{"phase":"Pending","containerStatuses":[{"state":{"waiting":{"reason":"CreateContainerConfigError","message":"couldn't find key NPM_TOKEN"}}}]}}`), nil
	}
	if err := c.podStopped(t.Context(), "pod"); err == nil || !strings.Contains(err.Error(), "couldn't find key NPM_TOKEN") {
		t.Fatalf("error = %v", err)
	}
}

func TestServeProxyRefusesACredentialItCannotRead(t *testing.T) {
	for _, bad := range []string{"", "../NAME", "NAME=host"} {
		if err := ServeProxy(t.Context(), nil, []string{bad}, io.Discard); err == nil || !strings.Contains(err.Error(), "--credential") {
			t.Errorf("%q: %v", bad, err)
		}
	}
}
