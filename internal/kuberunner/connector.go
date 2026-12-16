package kuberunner

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/egress"
	"github.com/LeonBerner/jidoka/internal/runner"
)

const (
	// setupAllowance is the time a Job may take beyond the run's own deadline.
	setupAllowance = 10 * time.Minute
	cleanupTimeout = 45 * time.Second
	maxLogTail     = 1 << 10
)

// Connector runs one agent per gVisor Job through kubectl.
type Connector struct {
	Config config.Kubernetes
	// Env names the Secret's keys that steps get as they are.
	Env []string
	// Credentials name the Secret's keys that only the egress proxy gets, and
	// the hosts it fills them in for.
	Credentials []config.Credential
	// Warm keeps the warm workspaces runs start from. Nil keeps none.
	Warm *WarmImages
	// RefreshToken asks the control plane for a new forge token for a run.
	// A run whose warm workspace was built for it gets one, since the build
	// took part of the hour a GitHub App token lasts. Nil keeps the token the
	// run came with.
	RefreshToken func(ctx context.Context, runID string) (string, error)

	run func(context.Context, io.Reader, int, ...string) ([]byte, error)
}

func (c Connector) command(ctx context.Context, input io.Reader, limit int, args ...string) ([]byte, error) {
	if c.run != nil {
		return c.run(ctx, input, limit, args...)
	}
	cmd := c.kubectl(ctx, "30s", args...)
	cmd.Stdin = input
	var out bytes.Buffer
	limited := &runner.LimitedWriter{Writer: &out, Remaining: limit}
	cmd.Stdout = limited
	var diagnostics commandDiagnostics
	cmd.Stderr = &diagnostics
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("kubernetes command interrupted: %w", ctx.Err())
		}
		if limited.Exceeded {
			return nil, runner.ErrOutputLimit
		}
		return nil, diagnostics.failure(err)
	}
	return out.Bytes(), nil
}

// kubectl is a kubectl command on the runner's cluster and namespace. No
// request to the cluster takes longer than timeout, or "0" for no limit.
func (c Connector) kubectl(ctx context.Context, timeout string, args ...string) *exec.Cmd {
	flags := []string{"--context", c.Config.Context, "--namespace", c.Config.Namespace, "--request-timeout=" + timeout}
	if c.Config.Kubeconfig != "" {
		flags = append(flags, "--kubeconfig", c.Config.Kubeconfig)
	}
	return exec.CommandContext(ctx, "kubectl", append(flags, args...)...)
}

func (c Connector) json(ctx context.Context, verb string, object any) error {
	body, err := json.Marshal(object)
	if err != nil {
		return err
	}
	_, err = c.command(ctx, bytes.NewReader(body), 1<<20, verb, "-f", "-", "-o", "name")
	return err
}

func (c Connector) get(ctx context.Context, kind, name string) (map[string]any, error) {
	body, err := c.command(ctx, nil, 1<<20, "get", kind, name, "-o", "json")
	if err != nil {
		return nil, err
	}
	var object map[string]any
	err = json.Unmarshal(body, &object)
	return object, err
}

func objectName(prefix, value string) string {
	sum := sha256.Sum256([]byte(value))
	return prefix + hex.EncodeToString(sum[:12])
}

// Execute runs one request in its own Job and removes the Job afterwards.
// Cancelling ctx stops the run. The Job of a run with Warm starts from the
// image of its warm workspace.
func (c Connector) Execute(ctx context.Context, request runnerv1.RunRequest, dataDirectory string) runner.RunResult {
	failure := func(err error) runner.RunResult {
		return runner.RunResult{State: runner.EndedState(ctx), Error: err.Error()}
	}
	if !runnerv1.ValidRunID(request.RunID) {
		return failure(fmt.Errorf("invalid run ID %q", request.RunID))
	}
	if err := c.Config.Validate(); err != nil {
		return failure(err)
	}
	if err := c.ready(ctx); err != nil {
		return failure(err)
	}
	timeout := time.Duration(request.TimeoutMillis) * time.Millisecond
	if err := runner.CheckTokenLasts(request, timeout, "a Kubernetes run"); err != nil {
		return failure(err)
	}
	start, image := c.startWarm(ctx, request, timeout)
	if ctx.Err() != nil {
		return failure(ctx.Err())
	}
	if start.Outcome == runnerv1.WarmBuilt && request.ForgeToken != "" && c.RefreshToken != nil {
		if fresh, err := c.RefreshToken(ctx, request.RunID); err == nil && fresh != "" {
			request.ForgeToken = fresh
		}
	}
	runContext, cancel := context.WithTimeout(ctx, timeout+setupAllowance)
	defer cancel()
	name := objectName("run-", request.RunID)
	result, err := c.runJob(runContext, name, request, timeout, dataDirectory, start, image)
	if errors.Is(err, errWarmImage) {
		// No container of the Pod has started, so the run has not either.
		start = start.Cold(err.Error())
		if err = c.deleteJob(name); err == nil {
			result, err = c.runJob(runContext, name, request, timeout, dataDirectory, start, warmImage{})
		}
	}
	if err != nil {
		result = runner.RunResult{State: runner.EndedState(runContext), Error: err.Error()}
	}
	if result.Warm == "" {
		result.Warm = start.Outcome
	}
	if err := c.deleteJob(name); err != nil {
		result.Error = strings.TrimSpace(result.Error + " " + err.Error())
	}
	return result
}

// deadline is how many seconds a Job whose work may take timeout gets.
func deadline(timeout time.Duration) int64 { return int64((timeout + setupAllowance).Seconds()) }

// startJob creates the Job and hands its init container the request, without
// the run's GitHub token. It returns the Job's Pod.
func (c Connector) startJob(ctx context.Context, name string, manifest map[string]any, request podRequest) (string, error) {
	if err := c.json(ctx, "create", manifest); err != nil {
		// A lost response can still have created the Job.
		if _, getErr := c.get(ctx, "job", name); getErr != nil {
			return "", err
		}
	}
	pod, err := c.awaitPod(ctx, name)
	if err != nil {
		return "", err
	}
	request.ForgeToken = ""
	body, err := json.Marshal(request)
	if err != nil {
		return "", err
	}
	_, err = c.command(ctx, bytes.NewReader(body), 1<<20, "exec", "-i", pod, "-c", "prepare", "--", "jidoka", "inside", "receive")
	return pod, err
}

// readExchange decodes a JSON file of the Pod's exchange volume into value.
func (c Connector) readExchange(ctx context.Context, pod, container, file string, value any) error {
	body, err := c.command(ctx, nil, runner.MaxResultBytes, "exec", pod, "-c", container, "--", "cat", "/exchange/"+file)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, value); err != nil {
		return fmt.Errorf("read sandbox result: %w", err)
	}
	return nil
}

func (c Connector) runJob(ctx context.Context, name string, request runnerv1.RunRequest, timeout time.Duration, dataDirectory string, start runner.WarmStart, image warmImage) (runner.RunResult, error) {
	var result runner.RunResult
	pod, err := c.startJob(ctx, name, c.manifest(name, deadline(timeout), image), podRequest{RunRequest: request, Opening: start.Line()})
	if err != nil {
		return result, err
	}
	// The token goes to the agent container, which starts only once the init
	// container has proved the network is locked down.
	if err = c.sendToken(ctx, pod, "agent", request.ForgeToken); err != nil {
		return result, fmt.Errorf("%w%s", err, c.prepareLog(ctx, pod))
	}
	events := c.newEventTailer(pod, request.RunID, dataDirectory)
	defer events.close()
	if err = c.awaitResult(ctx, pod, "agent", events); err != nil {
		return result, fmt.Errorf("%w%s", err, c.prepareLog(ctx, pod))
	}
	if err = c.readExchange(ctx, pod, "agent", "result.json", &result); err != nil {
		return result, err
	}
	events.sync(ctx)
	return result, nil
}

// eventTailer copies what the sandbox's event log gains into the runner's
// spool, where the daemon forwards it to the control plane. Activity is a
// display aid, so a copy failure never stops or fails the run.
type eventTailer struct {
	connector Connector
	pod       string
	remote    string
	spool     *runner.Spool
	offset    int64
	limit     int64
}

func (c Connector) newEventTailer(pod, runID, dataDirectory string) *eventTailer {
	if dataDirectory == "" {
		return nil
	}
	spool, err := runner.OpenSpool(filepath.Join(dataDirectory, "runs", runID, "events.jsonl"))
	if err != nil {
		return nil
	}
	return &eventTailer{
		connector: c,
		pod:       pod,
		remote:    "/exchange/runtime/runs/" + runID + "/events.jsonl",
		spool:     spool,
		limit:     MaxLog,
	}
}

func (t *eventTailer) sync(ctx context.Context) {
	if t == nil || t.offset >= t.limit || ctx.Err() != nil {
		return
	}
	remaining := int(t.limit - t.offset)
	// tail -c +N is 1-indexed: byte offset 0 is +1.
	chunk, err := t.connector.command(ctx, nil, remaining, "exec", t.pod, "-c", "agent", "--", "tail", "-c", fmt.Sprintf("+%d", t.offset+1), t.remote)
	if err != nil {
		if errors.Is(err, runner.ErrOutputLimit) {
			t.offset = t.limit
		}
		return
	}
	_, _ = t.spool.Write(chunk)
	t.offset += int64(len(chunk))
}

func (t *eventTailer) close() {
	if t != nil {
		t.spool.Close()
	}
}

// prepareLog returns the end of the init container's log. That container has
// no credentials, and its log says why the isolation checks failed.
func (c Connector) prepareLog(ctx context.Context, pod string) string {
	logs, err := c.command(context.WithoutCancel(ctx), nil, maxLogTail, "logs", pod, "-c", "prepare", "--tail=5")
	if err != nil || len(bytes.TrimSpace(logs)) == 0 {
		return ""
	}
	return ": " + strings.TrimSpace(string(logs))
}

// deleteJob reports success only once no Pod remains.
func (c Connector) deleteJob(name string) error {
	cleanup, cancel := context.WithTimeout(context.Background(), cleanupTimeout)
	defer cancel()
	unconfirmed := fmt.Errorf("kubernetes Job %s may still be running; delete it by hand", name)
	if _, err := c.command(cleanup, nil, 1<<20, "delete", "job", name, "--cascade=foreground", "--wait=true", "--timeout=30s", "--ignore-not-found"); err != nil {
		return unconfirmed
	}
	body, err := c.command(cleanup, nil, 1<<20, "get", "pods", "-l", "job-name="+name, "-o", "json")
	var list struct {
		Items []json.RawMessage `json:"items"`
	}
	if err != nil || json.Unmarshal(body, &list) != nil || len(list.Items) != 0 {
		return unconfirmed
	}
	return nil
}

func (c Connector) ready(ctx context.Context) error {
	for _, item := range [][2]string{{"runtimeclass", "gvisor"}, {"networkpolicy", "agent-isolation"}, {"networkpolicy", "proxy-isolation"}} {
		if _, err := c.get(ctx, item[0], item[1]); err != nil {
			if resourceMissing(err) {
				if item[0] == "runtimeclass" {
					return fmt.Errorf("the gvisor RuntimeClass is missing; configure gVisor on the cluster: %w", err)
				}
				return fmt.Errorf("runner policy %s is missing; run jidoka kubernetes install: %w", item[1], err)
			}
			return fmt.Errorf("could not verify Kubernetes %s %s: %w", item[0], item[1], err)
		}
	}
	// Ask only for the name, so the runner process never holds the Secret's values.
	if _, err := c.command(ctx, nil, 1<<10, "get", "secret", c.Config.Secret, "-o", "name"); err != nil {
		if resourceMissing(err) {
			return fmt.Errorf("the agent Secret %s is missing; create it with GH_TOKEN and a key for each name in credentials and env: %w", c.Config.Secret, err)
		}
		return fmt.Errorf("could not verify the agent Secret: %w", err)
	}
	proxy, err := c.get(ctx, "deployment", "jidoka-egress")
	if err != nil {
		if resourceMissing(err) {
			return fmt.Errorf("the sandbox egress proxy is missing; run jidoka kubernetes install: %w", err)
		}
		return fmt.Errorf("could not verify the sandbox egress proxy: %w", err)
	}
	status, _ := proxy["status"].(map[string]any)
	available, _ := status["availableReplicas"].(float64)
	if available < 1 {
		return fmt.Errorf("the sandbox egress proxy is not ready; it waits until the Secret %s holds a key for each name in credentials", c.Config.Secret)
	}
	return c.checkProxy(proxy)
}

func wait(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(time.Second):
		return nil
	}
}

// awaitPod returns the Job's Pod once its prepare container runs. It gives up
// when the node cannot pull a warm workspace's image.
func (c Connector) awaitPod(ctx context.Context, name string) (string, error) {
	for {
		body, err := c.command(ctx, nil, 1<<20, "get", "pods", "-l", "job-name="+name, "-o", "json")
		if err == nil {
			var list struct {
				Items []struct {
					Metadata struct {
						Name string `json:"name"`
					} `json:"metadata"`
					Status struct {
						Phase string `json:"phase"`
						Init  []struct {
							Name  string `json:"name"`
							State struct {
								Running *struct{} `json:"running"`
								Waiting struct {
									Reason  string `json:"reason"`
									Message string `json:"message"`
								} `json:"waiting"`
							} `json:"state"`
						} `json:"initContainerStatuses"`
					} `json:"status"`
				} `json:"items"`
			}
			if err = json.Unmarshal(body, &list); err != nil {
				return "", err
			}
			if len(list.Items) > 1 {
				return "", fmt.Errorf("refusing replacement or duplicate sandbox pods")
			}
			if len(list.Items) == 1 {
				pod := list.Items[0]
				if pod.Status.Phase == "Failed" {
					return "", fmt.Errorf("sandbox preparation failed")
				}
				for _, container := range pod.Status.Init {
					waiting := container.State.Waiting
					switch {
					case container.Name == "prepare" && container.State.Running != nil:
						return pod.Metadata.Name, nil
					case container.Name == "warm" && pullFailed(waiting.Reason):
						return "", fmt.Errorf("%w: %s", errWarmImage, strings.TrimSpace(waiting.Reason+" "+waiting.Message))
					}
				}
			}
		}
		if err := wait(ctx); err != nil {
			return "", err
		}
	}
}

// sendToken gives container the run's GitHub token, or an empty one when the
// run has none and the Secret's GH_TOKEN applies. The container starts after
// prepare, so this retries until it can reach it. Writing the token twice is harmless.
func (c Connector) sendToken(ctx context.Context, pod, container, token string) error {
	for {
		if _, err := c.command(ctx, strings.NewReader(token), 128, "exec", "-i", pod, "-c", container, "--", "jidoka", "inside", "token"); err == nil {
			return nil
		}
		if err := c.podStopped(ctx, pod); err != nil {
			return err
		}
		if err := wait(ctx); err != nil {
			return err
		}
	}
}

// awaitResult waits for the sandbox's container to finish, copying new event lines while
// it runs. A failed Kubernetes call says nothing about the agent, so only a
// gone or stopped Pod ends the wait.
func (c Connector) awaitResult(ctx context.Context, pod, container string, events *eventTailer) error {
	for {
		if _, err := c.command(ctx, nil, 128, "exec", pod, "-c", container, "--", "test", "-f", "/exchange/done"); err == nil {
			return nil
		}
		if err := c.podStopped(ctx, pod); err != nil {
			return err
		}
		events.sync(ctx)
		if err := wait(ctx); err != nil {
			return err
		}
	}
}

// podStopped says why the sandbox Pod can no longer run, or nil while it can.
func (c Connector) podStopped(ctx context.Context, pod string) error {
	object, err := c.get(ctx, "pod", pod)
	if resourceMissing(err) {
		return fmt.Errorf("sandbox Pod %s no longer exists", pod)
	}
	if err == nil {
		status, _ := object["status"].(map[string]any)
		if phase, _ := status["phase"].(string); phase == "Failed" || phase == "Succeeded" {
			return fmt.Errorf("sandbox stopped before it reported a result")
		}
		containers, _ := status["containerStatuses"].([]any)
		for _, each := range containers {
			container, _ := each.(map[string]any)
			state, _ := container["state"].(map[string]any)
			waiting, _ := state["waiting"].(map[string]any)
			if waiting["reason"] == "CreateContainerConfigError" {
				return fmt.Errorf("the sandbox cannot start: the Secret %s needs a key for each name in env: %v", c.Config.Secret, waiting["message"])
			}
		}
	}
	return nil
}

// manifest is the Job of a run. It gives the agent container GH_TOKEN and the
// keys in env from the Secret, and a placeholder for each credential, whose
// value only the egress proxy has. The init container checks the network before anything secret
// enters the Pod. With a warm workspace's image, one more init container runs
// that image and copies the warm workspace into the run's volumes. Nothing
// secret is in the Pod yet, and every other container runs the runner image.
func (c Connector) manifest(name string, deadline int64, warm warmImage) map[string]any {
	first := []any{c.container("prepare", "prepare")}
	agent := c.container("agent", "run")
	agent["workingDir"] = filepath.Dir(SourceDirectory)
	// With a GitHub App the Secret needs no token.
	environment := append(c.environment(), c.fromSecret(config.GitHubTokenEnv, true))
	for _, name := range c.Env {
		if name != config.GitHubTokenEnv {
			environment = append(environment, c.fromSecret(name, false))
		}
	}
	for _, credential := range c.Credentials {
		environment = append(environment, map[string]string{"name": credential.Name, "value": egress.SharedPlaceholder(credential.Name)})
	}
	agent["env"] = environment
	var selector map[string]string
	if warm.reference != "" {
		// The copy needs no request, so it goes first: a node that cannot pull
		// the image shows before the run has begun.
		unpack := c.container("warm", "warm")
		unpack["image"] = warm.reference
		first = slices.Insert(first, 0, any(unpack))
		// What a setup built for one architecture runs on no other.
		selector = map[string]string{"kubernetes.io/arch": warm.architecture}
	}
	return c.job(name, deadline, selector, first, agent)
}

// buildManifest is the Job that builds a warm workspace. Its containers run one
// after another: prepare checks the network, clone gets the Secret's GH_TOKEN
// and nothing else of it, and setup gets no credential. clone is left out when
// there is no repository.
func (c Connector) buildManifest(name string, deadline int64, clones bool) map[string]any {
	first := []any{c.container("prepare", "prepare")}
	if clones {
		clone := c.container("clone", "clone")
		clone["env"] = append(c.environment(), c.fromSecret(config.GitHubTokenEnv, true))
		first = append(first, clone)
	}
	return c.job(name, deadline, nil, first, c.container("setup", "setup"))
}

// fromSecret is the variable name, whose value is the Secret's key name.
func (c Connector) fromSecret(name string, optional bool) map[string]any {
	return map[string]any{"name": name, "valueFrom": map[string]any{"secretKeyRef": map[string]any{"name": c.Config.Secret, "key": name, "optional": optional}}}
}

// environment is what every container of a Job gets.
func (c Connector) environment() []any {
	return []any{map[string]string{"name": "HTTPS_PROXY", "value": c.Config.ProxyURL}, map[string]string{"name": "HTTP_PROXY", "value": c.Config.ProxyURL}, map[string]string{"name": "HOME", "value": HomeDirectory}, map[string]string{"name": "CODEX_HOME", "value": HomeDirectory + "/.codex"}, map[string]string{"name": "GIT_CONFIG_GLOBAL", "value": "/dev/null"}, map[string]string{"name": "GIT_CONFIG_NOSYSTEM", "value": "1"},
		// Only allowed hosts are reachable. Keep Claude Code from trying telemetry
		// and auto-update hosts.
		map[string]string{"name": "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC", "value": "1"}, map[string]string{"name": "DISABLE_AUTOUPDATER", "value": "1"}}
}

// container is a locked-down container that runs jidoka inside subcommand.
func (c Connector) container(name, subcommand string) map[string]any {
	security := map[string]any{"runAsNonRoot": true, "runAsUser": 1000, "runAsGroup": 1000, "allowPrivilegeEscalation": false, "readOnlyRootFilesystem": true, "capabilities": map[string]any{"drop": []string{"ALL"}}, "seccompProfile": map[string]string{"type": "RuntimeDefault"}}
	// Room for a full workspace and a full home, and for the rest.
	storage := fmt.Sprintf("%dMi", 2*c.Config.VolumeMebibytes()+4096)
	resources := map[string]any{"requests": map[string]string{"cpu": "1", "memory": "4Gi", "ephemeral-storage": storage}, "limits": map[string]string{"cpu": "2", "memory": "4Gi", "ephemeral-storage": storage}}
	return map[string]any{"name": name, "image": c.Config.Image, "command": []string{"jidoka", "inside", subcommand}, "securityContext": security, "resources": resources, "env": c.environment(), "volumeMounts": []any{map[string]any{"name": "exchange", "mountPath": "/exchange"}, map[string]any{"name": "source", "mountPath": filepath.Dir(SourceDirectory)}, map[string]any{"name": "home", "mountPath": HomeDirectory}, map[string]any{"name": "tmp", "mountPath": "/tmp"}}}
}

// job is a gVisor Job whose Pod runs the init containers in order and then
// container, on a node selector matches. Nothing of the Pod outlives it.
func (c Connector) job(name string, deadline int64, selector map[string]string, init []any, container map[string]any) map[string]any {
	volumes := []any{}
	for _, volume := range []string{"exchange", "source", "home", "tmp"} {
		volumes = append(volumes, map[string]any{"name": volume, "emptyDir": map[string]string{"sizeLimit": fmt.Sprintf("%dMi", c.Config.VolumeMebibytes())}})
	}
	pod := map[string]any{"runtimeClassName": "gvisor", "automountServiceAccountToken": false, "restartPolicy": "Never", "securityContext": map[string]any{"fsGroup": 1000}, "initContainers": init, "containers": []any{container}, "volumes": volumes}
	if selector != nil {
		pod["nodeSelector"] = selector
	}
	return map[string]any{"apiVersion": "batch/v1", "kind": "Job", "metadata": map[string]any{"name": name, "labels": map[string]string{"app.kubernetes.io/managed-by": "jidoka"}}, "spec": map[string]any{"backoffLimit": 0, "podReplacementPolicy": "Failed", "activeDeadlineSeconds": deadline, "ttlSecondsAfterFinished": 86400, "template": map[string]any{"metadata": map[string]any{"labels": map[string]string{"app": "jidoka-agent"}}, "spec": pod}}}
}
