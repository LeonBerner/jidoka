package kuberunner

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/google/go-containerregistry/pkg/name"
	"github.com/google/go-containerregistry/pkg/registry"
	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/empty"
	"github.com/google/go-containerregistry/pkg/v1/mutate"
	"github.com/google/go-containerregistry/pkg/v1/remote"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/egress"
	"github.com/LeonBerner/jidoka/internal/runner"
)

var warmKey = strings.Repeat("a", 64)

// imageRegistry is a registry with an arm64 runner image, and its host. deny
// makes it refuse every later call with that status.
func imageRegistry(t *testing.T) (warm *WarmImages, base string, deny func(status int)) {
	t.Helper()
	status := 0
	images := registry.New(registry.Logger(log.New(io.Discard, "", 0)))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if status != 0 && r.URL.Path != "/v2/" {
			w.WriteHeader(status)
			return
		}
		images.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	host := strings.TrimPrefix(server.URL, "http://")
	image, err := mutate.ConfigFile(empty.Image, &v1.ConfigFile{OS: "linux", Architecture: "arm64", Config: v1.Config{Labels: map[string]string{"kept": "yes"}}})
	if err != nil {
		t.Fatal(err)
	}
	tag, err := name.NewTag(host + "/runner:latest")
	if err != nil {
		t.Fatal(err)
	}
	if err := remote.Write(tag, image); err != nil {
		t.Fatal(err)
	}
	digest, err := image.Digest()
	if err != nil {
		t.Fatal(err)
	}
	return &WarmImages{Repository: host + "/jidoka-warm"}, host + "/runner@" + digest.String(), func(code int) { status = code }
}

func layerOf(t *testing.T) io.ReadCloser {
	t.Helper()
	source, home := t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(source, "workspace"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "workspace", "ready"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	var layer bytes.Buffer
	if err := Export(&layer, source, home); err != nil {
		t.Fatal(err)
	}
	return io.NopCloser(&layer)
}

// A pushed warm workspace is the runner image and one more layer. It is found
// by its key and runner image, and by no other.
func TestAPushedWarmWorkspaceIsFoundByItsKeyAndRunnerImage(t *testing.T) {
	warm, base, _ := imageRegistry(t)
	if _, _, ok, err := warm.find(t.Context(), base, warmKey); ok || err != nil {
		t.Fatalf("an empty repository holds one: %v, %v", ok, err)
	}
	about := warmLayer{WarmMeta: runner.WarmMeta{Branch: "main", Commit: strings.Repeat("c", 40)}, Architecture: "arm64"}
	if err := warm.push(t.Context(), base, warmKey, about, layerOf(t)); err != nil {
		t.Fatal(err)
	}
	found, meta, ok, err := warm.find(t.Context(), base, warmKey)
	if err != nil || !ok || meta != about.WarmMeta || found.architecture != "arm64" || !strings.HasPrefix(found.reference, warm.Repository+"@sha256:") {
		t.Fatalf("found = %+v, %+v, %v, %v", found, meta, ok, err)
	}
	reference, err := name.ParseReference(found.reference)
	if err != nil {
		t.Fatal(err)
	}
	image, err := remote.Image(reference)
	if err != nil {
		t.Fatal(err)
	}
	layers, err := image.Layers()
	if err != nil || len(layers) != 1 {
		t.Fatalf("layers = %d, err = %v", len(layers), err)
	}
	if file, err := image.ConfigFile(); err != nil || file.Config.Labels["kept"] != "yes" {
		t.Fatalf("the runner image's own configuration is gone: %+v, %v", file, err)
	}
	for _, other := range [][2]string{{base, strings.Repeat("b", 64)}, {"example.test/runner@sha256:" + strings.Repeat("a", 64), warmKey}} {
		if _, _, ok, err := warm.find(t.Context(), other[0], other[1]); ok || err != nil {
			t.Errorf("%v found one: %v", other, err)
		}
	}
}

// An export that breaks off never becomes an image.
func TestABrokenExportIsNotPushed(t *testing.T) {
	warm, base, _ := imageRegistry(t)
	whole, err := io.ReadAll(layerOf(t))
	if err != nil {
		t.Fatal(err)
	}
	for what, stream := range map[string]io.Reader{
		"it ends early":    &wholeTar{stream: bytes.NewReader(whole[:len(whole)-tarEnd]), finish: func() error { return nil }},
		"kubectl fails":    &wholeTar{stream: bytes.NewReader(whole), finish: func() error { return errors.New("exit status 1") }},
		"the read fails":   &wholeTar{stream: io.MultiReader(bytes.NewReader(whole), iotest.ErrReader(errors.New("reset"))), finish: func() error { return nil }},
		"it never started": &wholeTar{stream: bytes.NewReader(nil), finish: func() error { return nil }},
	} {
		if err := warm.push(t.Context(), base, warmKey, warmLayer{Architecture: "arm64"}, io.NopCloser(stream)); err == nil {
			t.Errorf("%s: the push succeeded", what)
		}
		if _, _, ok, _ := warm.find(t.Context(), base, warmKey); ok {
			t.Fatalf("%s: the repository holds an image", what)
		}
	}
	complete := &wholeTar{stream: iotest.OneByteReader(bytes.NewReader(whole)), finish: func() error { return nil }}
	if got, err := io.ReadAll(complete); err != nil || !bytes.Equal(got, whole) {
		t.Fatalf("a whole export read %d bytes of %d: %v", len(got), len(whole), err)
	}
}

func TestExportKeepsLinksAndModes(t *testing.T) {
	source, home := t.TempDir(), t.TempDir()
	workspace := filepath.Join(source, "workspace")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(filepath.Join(workspace, "bin"), 0o700))
	must(os.WriteFile(filepath.Join(workspace, "bin", "tool"), []byte("run"), 0o700))
	must(os.Symlink("bin/tool", filepath.Join(workspace, "link")))
	must(os.Link(filepath.Join(workspace, "bin", "tool"), filepath.Join(home, "same")))
	must(os.Mkdir(filepath.Join(home, "module"), 0o500))
	must(os.Mkdir(filepath.Join(source, "control"), 0o700))
	var layer bytes.Buffer
	must(Export(&layer, source, home))
	var got []string
	for reader := tar.NewReader(&layer); ; {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		must(err)
		line := header.FileInfo().Mode().String() + " " + header.Name
		if header.Linkname != "" {
			line += " -> " + header.Linkname
		}
		got = append(got, line)
	}
	for _, want := range []string{"drwx------ warm/workspace/bin/", "-rwx------ warm/workspace/bin/tool", "-rwx------ warm/home/same -> warm/workspace/bin/tool", "dr-x------ warm/home/module/"} {
		if !slices.Contains(got, want) {
			t.Errorf("the layer lacks %q: %q", want, got)
		}
	}
	if text := strings.Join(got, "\n"); !strings.Contains(text, "warm/workspace/link -> bin/tool") || strings.Contains(text, "control") {
		t.Errorf("layer = %q", got)
	}
}

// Only the container that clones gets a credential, the Secret's GH_TOKEN,
// and the setup's gets none.
func TestTheSetupsContainerGetsNoCredential(t *testing.T) {
	c := keeping()
	pod := func(clones bool) (init []any, setup string) {
		spec := c.buildManifest("warm", 300, clones)["spec"].(map[string]any)["template"].(map[string]any)["spec"].(map[string]any)
		if spec["runtimeClassName"] != "gvisor" || spec["automountServiceAccountToken"] != false {
			t.Fatal("unsafe Pod")
		}
		return spec["initContainers"].([]any), string(mustJSON(spec["containers"]))
	}
	init, setup := pod(true)
	if prepare := string(mustJSON(init[0])); strings.Contains(prepare+setup, "jidoka-agent") || strings.Contains(prepare+setup, "GH_TOKEN") || strings.Contains(prepare+setup, "placeholder") {
		t.Fatal("a container that does not clone gets a credential")
	}
	clone := string(mustJSON(init[1]))
	if !strings.Contains(clone, `"secretKeyRef":{"key":"GH_TOKEN","name":"jidoka-agent","optional":true}`) || strings.Contains(clone, "NPM_TOKEN") || strings.Contains(clone, "placeholder") {
		t.Fatalf("clone = %s", clone)
	}
	if init, _ := pod(false); len(init) != 1 {
		t.Fatalf("a build without a repository has %d init containers", len(init))
	}
}

// Only the container that copies the warm workspace runs its image, before
// anything secret is in the Pod, on a node of the architecture the setup ran
// on. prepare, which proves the network is locked down, runs the pinned image.
func TestOnlyTheCopyRunsTheWarmImage(t *testing.T) {
	c := Connector{Config: configuration()}
	spec := c.manifest("run", 300, warmImage{reference: "registry.test/warm@sha256:1", architecture: "arm64"})["spec"].(map[string]any)["template"].(map[string]any)["spec"].(map[string]any)
	if got := string(mustJSON(spec["nodeSelector"])); got != `{"kubernetes.io/arch":"arm64"}` {
		t.Fatalf("nodeSelector = %s", got)
	}
	var got []string
	for _, each := range append(spec["initContainers"].([]any), spec["containers"].([]any)...) {
		container := each.(map[string]any)
		got = append(got, container["name"].(string)+" "+container["image"].(string))
	}
	if want := []string{"warm registry.test/warm@sha256:1", "prepare " + c.Config.Image, "agent " + c.Config.Image}; !slices.Equal(got, want) {
		t.Fatalf("containers = %q, want %q", got, want)
	}
	if init := string(mustJSON(spec["initContainers"])); strings.Contains(init, "jidoka-agent") {
		t.Fatal("an init container received credentials")
	}
}

func TestVolumeSizeSetsTheVolumesAndTheStorage(t *testing.T) {
	c := Connector{Config: configuration()}
	c.Config.VolumeSize = "6Gi"
	text := string(mustJSON(c.manifest("run", 300, warmImage{})))
	if strings.Count(text, `"sizeLimit":"6144Mi"`) != 4 || !strings.Contains(text, `"ephemeral-storage":"16384Mi"`) {
		t.Fatalf("manifest = %s", text)
	}
}

// warmRun runs a request with Warm whose image is in the repository, on a
// fake cluster that decide may answer for first. It returns the Pods' requests.
func warmRun(t *testing.T, c *Connector, decide func(line string) ([]byte, bool)) (runner.RunResult, []string) {
	t.Helper()
	deleted := false
	fakeCluster(c, &deleted, true, func(context.Context) error { return nil })
	base := c.run
	var requests []string
	c.run = func(ctx context.Context, input io.Reader, limit int, args ...string) ([]byte, error) {
		line := strings.Join(args, " ")
		if args[0] == "create" {
			deleted = false
		}
		if strings.HasSuffix(line, "jidoka inside receive") {
			body, _ := io.ReadAll(input)
			requests = append(requests, string(body))
		}
		if decide != nil && !deleted {
			if answer, ok := decide(line); ok {
				return answer, nil
			}
		}
		return base(ctx, input, limit, args...)
	}
	request := fixtureRequest()
	request.Warm = &runnerv1.Warm{Key: warmKey, Commit: strings.Repeat("c", 40), Run: "true"}
	return c.Execute(t.Context(), request, t.TempDir()), requests
}

// A node that cannot pull the warm workspace's image leaves the run cold: it
// starts over from the runner image.
func TestARunWhoseWarmImageCannotBePulledStartsCold(t *testing.T) {
	warm, base, _ := imageRegistry(t)
	if err := warm.push(t.Context(), base, warmKey, warmLayer{Architecture: "arm64"}, layerOf(t)); err != nil {
		t.Fatal(err)
	}
	c := Connector{Config: configuration(), Warm: warm}
	c.Config.Image = base
	hit, requests := warmRun(t, &c, nil)
	if hit.State != runner.StateSucceeded || hit.Warm != runnerv1.WarmHit || len(requests) != 1 || !strings.Contains(requests[0], "kept from an earlier run") {
		t.Fatalf("result = %+v, requests = %q", hit, requests)
	}
	pods := 0
	cold, requests := warmRun(t, &c, func(line string) ([]byte, bool) {
		if !strings.HasPrefix(line, "get pods ") {
			return nil, false
		}
		pods++
		return []byte(`{"items":[{"metadata":{"name":"test-pod"},"status":{"initContainerStatuses":[{"name":"warm","state":{"waiting":{"reason":"ImagePullBackOff","message":"denied"}}}]}}]}`), pods == 1
	})
	if cold.State != runner.StateSucceeded || cold.Warm != runnerv1.WarmCold || len(requests) != 1 || !strings.Contains(requests[0], "the cluster cannot pull its image: ImagePullBackOff denied") {
		t.Fatalf("result = %+v, requests = %q", cold, requests)
	}
}

// A registry the runner cannot push to starts no build, and the run is cold.
func TestNoSetupRunsWhenTheRunnerCannotPush(t *testing.T) {
	warm, base, deny := imageRegistry(t)
	c := Connector{Config: configuration(), Warm: warm}
	c.Config.Image = base
	for status, want := range map[int]string{http.StatusForbidden: "the runner cannot push to", http.StatusInternalServerError: "look for its image in"} {
		deny(status)
		result, requests := warmRun(t, &c, nil)
		if result.State != runner.StateSucceeded || result.Warm != runnerv1.WarmCold || len(requests) != 1 || !strings.Contains(requests[0], want) {
			t.Errorf("HTTP %d: result = %+v, requests = %q", status, result, requests)
		}
	}
}

// A run whose copy fails starts with both volumes empty, and says why.
func TestACopyThatFailsLeavesTheRunCold(t *testing.T) {
	exchange, source, home, warm := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(warm, "workspace", "src"), 0o700); err != nil {
		t.Fatal(err)
	}
	// The image holds no home.
	if err := os.WriteFile(filepath.Join(exchange, "request.json"), mustJSON(podRequest{RunRequest: runnerv1.RunRequest{Warm: &runnerv1.Warm{Key: warmKey}}, Opening: "Warm workspace"}), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := CopyWarm(t.Context(), exchange, source, home, warm); err != nil {
		t.Fatal(err)
	}
	for _, directory := range []string{filepath.Join(source, "workspace"), home} {
		if entries, err := os.ReadDir(directory); err != nil || len(entries) != 0 {
			t.Errorf("%s holds %v, err = %v", directory, entries, err)
		}
	}
	request, err := readPodRequest(exchange)
	if err != nil {
		t.Fatal(err)
	}
	if line, outcome := howStarted(exchange, request); outcome != runnerv1.WarmCold || !strings.HasPrefix(line, "No warm workspace aaaaaaa: copy the warm workspace: ") {
		t.Fatalf("the run says %q and reports %q", line, outcome)
	}
}

// The clone uses the run's token, which is gone from the exchange volume
// before the setup starts. Both trust the certificate of the egress proxy,
// which signs for every host a credential is bound to. The setup's container
// then holds what later runs start with, and waits to be exported.
func TestABuildClonesWithTheTokenAndSetsUpWithoutIt(t *testing.T) {
	remote := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		command := exec.Command("git", args...)
		command.Dir = remote
		command.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.test", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.test")
		output, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, output)
		}
		return strings.TrimSpace(string(output))
	}
	git("init", "--quiet", "--initial-branch=main")
	git("commit", "--quiet", "--allow-empty", "-m", "first")
	commit := git("rev-parse", "HEAD")
	shared, err := egress.NewShared(nil, nil, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(shared)
	defer server.Close()
	access, err := egress.SharedAccess(t.Context(), server.URL)
	if err != nil {
		t.Fatal(err)
	}
	// A git that keeps the certificates the clone trusts.
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin, cloneRoots := t.TempDir(), filepath.Join(t.TempDir(), "roots")
	shim := fmt.Sprintf("#!/bin/sh\ncase \" $* \" in *' clone '*) cp \"$GIT_SSL_CAINFO\" %q ;; esac\nexec %q \"$@\"\n", cloneRoots, realGit)
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(shim), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv(runner.AccessEnv, "")

	build := func(proxy, commit string) (exchange, root, home string) {
		t.Helper()
		exchange, root, home = t.TempDir(), t.TempDir(), t.TempDir()
		request := podRequest{RunRequest: fixtureRequest()}
		request.Warm = &runnerv1.Warm{Key: warmKey, Commit: commit, Run: `echo "${GH_TOKEN:-unset}" > "$HOME/token"; git rev-parse HEAD > "$HOME/head"; cat "$SSL_CERT_FILE" > "$HOME/roots"`}
		if err := os.WriteFile(filepath.Join(exchange, "request.json"), mustJSON(request), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := ReceiveToken(strings.NewReader("ghs_run_token"), exchange); err != nil {
			t.Fatal(err)
		}
		var cloner runner.WarmCloner
		cloner.CloneFrom("https://github.com/owner/repo.git", remote)
		if err := Clone(t.Context(), proxy, exchange, root, cloner); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(exchange, tokenFile)); err == nil {
			t.Fatal("the token outlives the clone")
		}
		ctx, stop := context.WithCancel(t.Context())
		finished := make(chan error, 1)
		go func() { finished <- SetUp(ctx, proxy, exchange, root, home) }()
		waitContext, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		if err := waitFile(waitContext, filepath.Join(exchange, "done")); err != nil {
			t.Fatal(err)
		}
		stop()
		if err := <-finished; err != nil {
			t.Fatal(err)
		}
		return exchange, root, home
	}
	read := func(parts ...string) string {
		t.Helper()
		body, err := os.ReadFile(filepath.Join(parts...))
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(body))
	}

	exchange, root, home := build(server.URL, commit)
	if got := read(home, "token"); got != "unset" {
		t.Errorf("the setup got the token %q", got)
	}
	if got := read(home, "head"); got != commit {
		t.Errorf("the setup ran at %q, want %q", got, commit)
	}
	for what, roots := range map[string]string{"clone": read(cloneRoots), "setup": read(home, "roots")} {
		if !strings.Contains(roots, strings.TrimSpace(access.Authority)) {
			t.Errorf("the %s does not trust the egress proxy", what)
		}
	}
	var about warmLayer
	if err := json.Unmarshal([]byte(read(exchange, layerFile)), &about); err != nil || about.Branch != "main" || about.Commit != commit || about.Architecture != runtime.GOARCH {
		t.Errorf("layer = %+v, err = %v", about, err)
	}
	if _, err := os.Stat(filepath.Join(root, "control")); err == nil {
		t.Error("the setup's control directory is left")
	}

	exchange, _, home = build(server.URL, strings.Repeat("0", 40))
	if result := read(exchange, "result.json"); !strings.Contains(result, "clone owner/repo at 0000") || strings.Contains(result, "ghs_run_token") {
		t.Errorf("result = %s", result)
	}
	if _, err := os.Stat(filepath.Join(home, "token")); err == nil {
		t.Error("the setup ran after a clone that failed")
	}

	exchange, _, _ = build("http://127.0.0.1:1", commit)
	if result := read(exchange, "result.json"); !strings.Contains(result, "ask the egress proxy for its certificate") {
		t.Errorf("result = %s", result)
	}
}
