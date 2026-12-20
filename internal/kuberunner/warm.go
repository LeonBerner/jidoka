package kuberunner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/egress"
	"github.com/LeonBerner/jidoka/internal/runner"
)

// The files of the exchange volume that only warm workspaces use.
const (
	// layerFile is a build's warmLayer.
	layerFile = "warm.json"
	// coldFile says why CopyWarm could not copy the warm workspace.
	coldFile = "cold"
)

// podRequest is what a Job's Pod gets: the request, with placeholders in place
// of its tokens, and its way through the egress proxy.
type podRequest struct {
	runnerv1.RunRequest
	// Opening is the line that says how the run's workspace started.
	Opening string `json:"opening,omitempty"`
	// Access holds the password that picks the run's credentials in the egress
	// proxy.
	Access egress.Access `json:"access"`
	// Environment holds each credential in runner.yaml as NAME=placeholder.
	Environment []string `json:"environment,omitempty"`
}

func readPodRequest(exchange string) (podRequest, error) {
	var request podRequest
	body, err := os.ReadFile(filepath.Join(exchange, "request.json"))
	if err == nil {
		err = json.Unmarshal(body, &request)
	}
	if err != nil {
		return request, fmt.Errorf("read sandbox request: %w", err)
	}
	return request, nil
}

// startWarm finds the image a run with Warm starts from, and builds it first
// when the repository has none for the key. It never fails the run.
func (c Connector) startWarm(ctx context.Context, request runnerv1.RunRequest, timeout time.Duration) (runner.WarmStart, warmImage) {
	var builds *runner.WarmBuilds
	if c.Warm != nil {
		builds = &c.Warm.builds
	}
	find := func(ctx context.Context) (warmImage, runner.WarmMeta, bool, error) {
		return c.Warm.find(ctx, c.Config.Image, request.Warm.Key)
	}
	return runner.StartKept(ctx, builds, request, []string{request.ForgeToken}, runner.KeptWarm[warmImage]{
		Find: find,
		Build: func(ctx context.Context) (warmImage, runner.WarmMeta, error) {
			if err := c.Warm.checkPush(c.Config.Image, request.Warm.Key); err != nil {
				return warmImage{}, runner.WarmMeta{}, err
			}
			if err := c.buildWarm(ctx, request, timeout); err != nil {
				return warmImage{}, runner.WarmMeta{}, err
			}
			image, meta, ok, err := find(ctx)
			if err == nil && !ok {
				err = fmt.Errorf("%s does not have the image that was pushed to it", c.Warm.Repository)
			}
			return image, meta, err
		},
	})
}

// buildWarm runs the setup in a Job of its own, under gVisor and behind the
// egress proxy as a run's is. Then it pushes the image of what the setup left.
// Only the container that clones gets the password that picks the run's forge
// token in the proxy, and it ends before the setup's container starts.
func (c Connector) buildWarm(ctx context.Context, request runnerv1.RunRequest, timeout time.Duration) (err error) {
	ctx, cancel := context.WithTimeout(ctx, timeout+setupAllowance)
	defer cancel()
	// Two runners can build one key at once, so the Job's name is the run's.
	job := objectName("warm-", request.RunID)
	defer func() { err = errors.Join(err, c.deleteJob(job)) }()
	clones := request.Repository != ""
	build := runnerv1.RunRequest{
		RunID: request.RunID, JobID: request.JobID, Pipeline: request.Pipeline, Repository: request.Repository,
		ForgeKind: request.ForgeKind, ForgeAPIURL: request.ForgeAPIURL, Warm: request.Warm,
		TimeoutMillis: request.TimeoutMillis, GitName: request.GitName, GitEmail: request.GitEmail,
	}
	// The setup's run holds nothing, and the clone's the run's token.
	setup, err := c.newRun(runnerv1.RunRequest{}, false, timeout)
	if err != nil {
		return err
	}
	runs := []*registeredRun{&setup}
	var clone registeredRun
	if clones {
		withToken := build
		withToken.ForgeToken = request.ForgeToken
		if clone, err = c.newRun(withToken, false, timeout); err != nil {
			return err
		}
		runs = append(runs, &clone)
		build.ForgeToken = clone.pod.ForgeToken
	}
	if err := c.register(ctx, runs...); err != nil {
		return fmt.Errorf("register the build with the egress proxy: %w", err)
	}
	defer func() {
		// A build tells by its own result whether it worked, so a proxy that
		// lost it changes nothing.
		ended := []registeredRun{setup}
		if clones {
			ended = append(ended, clone)
		}
		_ = c.unregister(ended...)
	}()
	pod, err := c.startJob(ctx, job, c.buildManifest(job, deadline(timeout), clones), podRequest{RunRequest: build, Access: setup.pod.Access})
	if err != nil {
		return err
	}
	if clones {
		if err := c.sendAccess(ctx, pod, "clone", clone.pod.Access); err != nil {
			return fmt.Errorf("%w%s", err, c.prepareLog(ctx, pod))
		}
	}
	if err := c.awaitResult(ctx, pod, "setup", nil); err != nil {
		return fmt.Errorf("%w%s", err, c.prepareLog(ctx, pod))
	}
	var result runner.RunResult
	if err := c.readExchange(ctx, pod, "setup", "result.json", &result); err != nil {
		return err
	}
	if result.State != runner.StateSucceeded {
		return errors.New(result.Error)
	}
	var about warmLayer
	if err := c.readExchange(ctx, pod, "setup", layerFile, &about); err != nil {
		return err
	}
	layer, err := c.export(ctx, pod)
	if err != nil {
		return err
	}
	defer layer.Close()
	return c.Warm.push(ctx, c.Config.Image, request.Warm.Key, about, layer)
}

func (c Connector) export(ctx context.Context, pod string) (io.ReadCloser, error) {
	ctx, cancel := context.WithCancel(ctx)
	cmd := c.kubectl(ctx, "0", "exec", pod, "-c", "setup", "--", "jidoka", "inside", "export")
	var diagnostics commandDiagnostics
	cmd.Stderr = &diagnostics
	output, err := cmd.StdoutPipe()
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		cancel()
		return nil, fmt.Errorf("export the warm workspace: %w", err)
	}
	finished := false
	finish := func() error {
		if finished {
			return nil
		}
		finished = true
		if err := cmd.Wait(); err != nil {
			return fmt.Errorf("export the warm workspace: %w", diagnostics.failure(err))
		}
		return nil
	}
	return &exportStream{Reader: &wholeTar{stream: output, finish: finish}, close: func() { cancel(); _ = finish() }}, nil
}

type exportStream struct {
	io.Reader
	close func()
}

func (e *exportStream) Close() error { e.close(); return nil }

// Clone is jidoka inside clone, which the build's second init container runs.
// It clones the repository through the egress proxy with the access the
// connector sent it, whose password picks the run's forge token. Its container
// ends before the setup's starts. A clone that fails leaves the result of the
// build.
func Clone(ctx context.Context, exchange, root string, cloner runner.WarmCloner) error {
	request, err := readPodRequest(exchange)
	if err != nil {
		return err
	}
	access, err := readAccess(ctx, exchange)
	if err != nil {
		return err
	}
	var meta runner.WarmMeta
	if err = useProxy(access); err == nil {
		meta, err = cloner.CloneInside(ctx, request.RunRequest, root)
	}
	if err != nil {
		reason := runnerv1.MaskSecrets(err.Error(), proxyPassword(access))
		return runner.WriteResult(filepath.Join(exchange, "result.json"), runner.RunResult{State: runner.StateFailed, Error: reason})
	}
	return writeLayer(exchange, warmLayer{WarmMeta: meta})
}

func writeLayer(exchange string, about warmLayer) error {
	body, err := json.Marshal(about)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(exchange, layerFile), body, 0o600)
}

// SetUp is jidoka inside setup, which the build's container runs. It runs the
// setup and writes the build's result. Then it stays alive until the Job is
// deleted, so that the connector can export what the setup left.
func SetUp(ctx context.Context, exchange, root, home string) error {
	path := filepath.Join(exchange, "result.json")
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		result := runner.RunResult{State: runner.StateSucceeded}
		if err := setUp(ctx, exchange, root, home); err != nil {
			result = runner.RunResult{State: runner.StateFailed, Error: err.Error()}
		}
		if err := runner.WriteResult(path, result); err != nil {
			return err
		}
	}
	return stayDone(ctx, exchange)
}

func setUp(ctx context.Context, exchange, root, home string) error {
	request, err := readPodRequest(exchange)
	if err != nil {
		return err
	}
	if request.Warm == nil {
		return errors.New("the run has no warm workspace to build")
	}
	setup, err := runner.WarmSetup(request.RunRequest)
	if err != nil {
		return err
	}
	var about warmLayer
	cloned := request.Repository != ""
	if cloned {
		body, err := os.ReadFile(filepath.Join(exchange, layerFile))
		if err == nil {
			err = json.Unmarshal(body, &about)
		}
		if err != nil {
			return fmt.Errorf("read what the clone is of: %w", err)
		}
	}
	if err := useProxy(request.Access); err != nil {
		return err
	}
	if err := runner.SetUpInside(ctx, setup, root, home, filepath.Join(exchange, "runtime"), cloned); err != nil {
		return err
	}
	about.Architecture = runtime.GOARCH
	return writeLayer(exchange, about)
}

// CopyWarm is jidoka inside warm, which the image of a warm workspace runs
// before the Pod's other containers. It gives the run its copy of the
// workspace and home in warm. It never fails the run: one it cannot copy
// starts with both empty, and coldFile says why.
func CopyWarm(ctx context.Context, exchange, source, home, warm string) error {
	workspace := filepath.Join(source, "workspace")
	if err := os.MkdirAll(workspace, 0o700); err != nil {
		return err
	}
	var err error
	for from, to := range map[string]string{"workspace": workspace, "home": home} {
		if err = runner.CopyEntries(ctx, filepath.Join(warm, from), to); err != nil {
			break
		}
	}
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	reason := fmt.Sprintf("copy the warm workspace: %v", err)
	return errors.Join(runner.EmptyDirectory(workspace), runner.EmptyDirectory(home), os.WriteFile(filepath.Join(exchange, coldFile), []byte(reason), 0o600))
}

// howStarted is the line that says how the run in the Pod started. It also
// returns "", or WarmCold when CopyWarm could not copy the warm workspace after
// all.
func howStarted(exchange string, request podRequest) (string, runnerv1.WarmOutcome) {
	reason, err := os.ReadFile(filepath.Join(exchange, coldFile))
	if err != nil || request.Warm == nil {
		return request.Opening, ""
	}
	cold := runner.WarmStart{Key: request.Warm.Key}.Cold(string(bytes.TrimSpace(reason)))
	return cold.Line(), cold.Outcome
}

var errWarmImage = errors.New("the cluster cannot pull its image")

// pullFailed reports whether a container that waits for reason will not get
// its image. One failed try is not enough to say so.
func pullFailed(reason string) bool {
	return slices.Contains([]string{"ImagePullBackOff", "InvalidImageName", "ErrImageNeverPull"}, reason)
}
