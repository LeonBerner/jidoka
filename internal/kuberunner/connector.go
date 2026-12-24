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
	"strings"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/runner"
)

const (
	setupAllowance = 10 * time.Minute
	cleanupTimeout = 45 * time.Second
	maxLogTail     = 1 << 10
)

type Connector struct {
	Config      config.Kubernetes
	Env         []string
	Credentials []config.Credential

	run func(context.Context, io.Reader, int, ...string) ([]byte, error)
}

func (c Connector) command(ctx context.Context, input io.Reader, limit int, args ...string) ([]byte, error) {
	if c.run != nil {
		return c.run(ctx, input, limit, args...)
	}
	flags := []string{"--context", c.Config.Context, "--namespace", c.Config.Namespace, "--request-timeout=30s"}
	if c.Config.Kubeconfig != "" {
		flags = append(flags, "--kubeconfig", c.Config.Kubeconfig)
	}
	cmd := exec.CommandContext(ctx, "kubectl", append(flags, args...)...)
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
	registered, err := c.newRun(request, true, timeout)
	if err == nil {
		err = c.register(ctx, &registered)
	}
	if err != nil {
		return failure(fmt.Errorf("register the run with the egress proxy: %w", err))
	}
	runContext, cancel := context.WithTimeout(ctx, timeout+setupAllowance)
	defer cancel()
	name := objectName("run-", request.RunID)
	pod := registered.pod
	pod.ResultKey = runner.NewResultKey()
	result, err := c.runJob(runContext, name, pod, timeout, dataDirectory)
	if err != nil {
		result = runner.RunResult{State: runner.EndedState(runContext), Error: err.Error()}
	}
	var ended []string
	if err := c.deleteJob(name); err != nil {
		ended = append(ended, err.Error())
	}
	// The run is over only once its Pod is gone, since its steps could still
	// use the proxy.
	if err := c.unregister(registered); err != nil && (result.State != runner.StateSucceeded || !errors.Is(err, errRestartedProxy)) {
		ended = append(ended, err.Error())
	}
	result.Error = strings.TrimSpace(strings.Join(append([]string{result.Error}, ended...), " "))
	return result
}

// deadline is in seconds.
func deadline(timeout time.Duration) int64 { return int64((timeout + setupAllowance).Seconds()) }

func (c Connector) startJob(ctx context.Context, name string, manifest map[string]any, request podRequest) (string, error) {
	if err := c.json(ctx, "create", manifest); err != nil {
		// The Job can exist even when the response to its create was lost.
		if _, getErr := c.get(ctx, "job", name); getErr != nil {
			return "", err
		}
	}
	pod, err := c.awaitPod(ctx, name)
	if err != nil {
		return "", err
	}
	body, err := json.Marshal(request)
	if err != nil {
		return "", err
	}
	_, err = c.command(ctx, bytes.NewReader(body), 1<<20, "exec", "-i", pod, "-c", "prepare", "--", "jidoka", "inside", "receive")
	return pod, err
}

func (c Connector) readResult(ctx context.Context, pod string, key runner.ResultKey) (runner.RunResult, error) {
	body, err := c.command(ctx, nil, runner.MaxResultBytes, "exec", pod, "-c", "agent", "--", "cat", "/exchange/result.json")
	if err != nil {
		return runner.RunResult{}, err
	}
	result, err := runner.OpenResult(body, key)
	if err != nil {
		return result, fmt.Errorf("read sandbox result: %w", err)
	}
	return result, nil
}

func (c Connector) runJob(ctx context.Context, name string, request podRequest, timeout time.Duration, dataDirectory string) (runner.RunResult, error) {
	var result runner.RunResult
	pod, err := c.startJob(ctx, name, c.manifest(name, deadline(timeout)), request)
	if err != nil {
		return result, err
	}
	events := c.newEventTailer(pod, request.RunID, dataDirectory)
	defer events.close()
	if err = c.awaitResult(ctx, pod, events); err != nil {
		return result, fmt.Errorf("%w%s", err, c.prepareLog(ctx, pod))
	}
	if result, err = c.readResult(ctx, pod, request.ResultKey); err != nil {
		return result, err
	}
	events.sync(ctx)
	return result, nil
}

// Activity is a display aid, so a copy failure never stops or fails the run.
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

// The init container has no credentials, so its log is safe to show.
func (c Connector) prepareLog(ctx context.Context, pod string) string {
	logs, err := c.command(context.WithoutCancel(ctx), nil, maxLogTail, "logs", pod, "-c", "prepare", "--tail=5")
	if err != nil || len(bytes.TrimSpace(logs)) == 0 {
		return ""
	}
	return ": " + strings.TrimSpace(string(logs))
}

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
					if container.Name == "prepare" && container.State.Running != nil {
						return pod.Metadata.Name, nil
					}
				}
			}
		}
		if err := wait(ctx); err != nil {
			return "", err
		}
	}
}

// A failed Kubernetes call says nothing about the agent, so only a gone or stopped Pod ends the
// wait.
func (c Connector) awaitResult(ctx context.Context, pod string, events *eventTailer) error {
	for {
		if _, err := c.command(ctx, nil, 128, "exec", pod, "-c", "agent", "--", "test", "-f", "/exchange/done"); err == nil {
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

// manifest keeps the run's tokens and the credentials in runner.yaml in the
// egress proxy. The Pod gets only placeholders and a password.
func (c Connector) manifest(name string, deadline int64) map[string]any {
	agent := c.container("agent", "run")
	agent["workingDir"] = filepath.Dir(SourceDirectory)
	environment := c.environment()
	for _, name := range c.Env {
		if name != config.GitHubTokenEnv {
			environment = append(environment, c.fromSecret(name))
		}
	}
	agent["env"] = environment
	return c.job(name, deadline, c.container("prepare", "prepare"), agent)
}

func (c Connector) fromSecret(name string) map[string]any {
	return map[string]any{"name": name, "valueFrom": map[string]any{"secretKeyRef": map[string]any{"name": c.Config.Secret, "key": name, "optional": false}}}
}

func (c Connector) environment() []any {
	return []any{map[string]string{"name": "HOME", "value": HomeDirectory}, map[string]string{"name": "CODEX_HOME", "value": HomeDirectory + "/.codex"}, map[string]string{"name": "GIT_CONFIG_GLOBAL", "value": "/dev/null"}, map[string]string{"name": "GIT_CONFIG_NOSYSTEM", "value": "1"},
		// Only allowed hosts are reachable. Keep Claude Code from trying telemetry
		// and auto-update hosts.
		map[string]string{"name": "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC", "value": "1"}, map[string]string{"name": "DISABLE_AUTOUPDATER", "value": "1"}}
}

func (c Connector) container(name, subcommand string) map[string]any {
	security := map[string]any{"runAsNonRoot": true, "runAsUser": 1000, "runAsGroup": 1000, "allowPrivilegeEscalation": false, "readOnlyRootFilesystem": true, "capabilities": map[string]any{"drop": []string{"ALL"}}, "seccompProfile": map[string]string{"type": "RuntimeDefault"}}
	// Room for a full workspace and a full home, and for the rest.
	storage := fmt.Sprintf("%dMi", 2*c.Config.VolumeMebibytes()+4096)
	resources := map[string]any{"requests": map[string]string{"cpu": "1", "memory": "4Gi", "ephemeral-storage": storage}, "limits": map[string]string{"cpu": "2", "memory": "4Gi", "ephemeral-storage": storage}}
	return map[string]any{"name": name, "image": c.Config.Image, "command": []string{"jidoka", "inside", subcommand}, "securityContext": security, "resources": resources, "env": c.environment(), "volumeMounts": []any{map[string]any{"name": "exchange", "mountPath": "/exchange"}, map[string]any{"name": "source", "mountPath": filepath.Dir(SourceDirectory)}, map[string]any{"name": "home", "mountPath": HomeDirectory}, map[string]any{"name": "tmp", "mountPath": "/tmp"}}}
}

func (c Connector) job(name string, deadline int64, init, container map[string]any) map[string]any {
	volumes := []any{}
	for _, volume := range []string{"exchange", "source", "home", "tmp"} {
		volumes = append(volumes, map[string]any{"name": volume, "emptyDir": map[string]string{"sizeLimit": fmt.Sprintf("%dMi", c.Config.VolumeMebibytes())}})
	}
	pod := map[string]any{"runtimeClassName": "gvisor", "automountServiceAccountToken": false, "restartPolicy": "Never", "securityContext": map[string]any{"fsGroup": 1000}, "initContainers": []any{init}, "containers": []any{container}, "volumes": volumes}
	return map[string]any{"apiVersion": "batch/v1", "kind": "Job", "metadata": map[string]any{"name": name, "labels": map[string]string{"app.kubernetes.io/managed-by": "jidoka"}}, "spec": map[string]any{"backoffLimit": 0, "podReplacementPolicy": "Failed", "activeDeadlineSeconds": deadline, "ttlSecondsAfterFinished": 86400, "template": map[string]any{"metadata": map[string]any{"labels": map[string]string{"app": "jidoka-agent"}}, "spec": pod}}}
}
