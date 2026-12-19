package agentrunner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/google/go-containerregistry/pkg/name"
	"github.com/google/go-containerregistry/pkg/registry"
	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/empty"
	"github.com/google/go-containerregistry/pkg/v1/mutate"
	"github.com/google/go-containerregistry/pkg/v1/remote"

	"github.com/LeonBerner/jidoka/internal/egress"
	"github.com/LeonBerner/jidoka/internal/kuberunner"
	"github.com/LeonBerner/jidoka/internal/runner"
)

// The fake cluster of the Kubernetes runner's tests: a kubectl whose Pods are
// processes on this machine, and an image registry.

// jobPath is the directory that stands for the Pod of a Job, whose name the
// Pod shares. It holds the Pod's volumes.
func jobPath(state, job string) string { return filepath.Join(state, "jobs", job) }

// fakeEgressHost is the egress proxy's name in the cluster. The fake has no
// DNS, so a Pod gets the proxy's address in its place.
const fakeEgressHost = "jidoka-egress:3128"

// fakeEgress serves the cluster's egress proxy, which holds the Secret's
// GH_TOKEN. kubectl exec reaches its registrations, and the steps the proxy,
// at the addresses in the cluster's egress file.
func fakeEgress(t *testing.T, state string) {
	t.Helper()
	held := map[string]func() (string, error){}
	for _, entry := range strings.Split(strings.TrimSpace(secretValues), "\n") {
		name, value, _ := strings.Cut(entry, "=")
		held[name] = func() (string, error) { return value, nil }
	}
	// The cluster's own proxy reaches only public hosts on port 443, and the
	// fake forge is neither, so this one takes registrations as it does and
	// reaches any host.
	proxy, err := egress.New(egress.Options{Held: held})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(proxy.Close)
	steps, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	registrations, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	proxy.Serve(steps)
	proxy.ServeRegistrations(registrations)
	addresses := registrations.Addr().String() + "\n" + steps.Addr().String()
	if err := os.WriteFile(filepath.Join(state, "egress"), []byte(addresses), 0o600); err != nil {
		t.Fatal(err)
	}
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
	// pod is the directory of the Pod an exec names, and volume maps a path
	// inside it to the one that stands for it.
	var pod string
	addresses, err := os.ReadFile(filepath.Join(state, "egress"))
	if err != nil {
		return fail(err.Error())
	}
	registrations, steps, _ := strings.Cut(string(addresses), "\n")
	if strings.HasPrefix(line, "exec -i deploy/jidoka-egress -c proxy -- jidoka kubernetes ") {
		var batch []json.RawMessage
		if err := json.NewDecoder(os.Stdin).Decode(&batch); err != nil {
			return fail(err.Error())
		}
		method := map[string]string{"register": http.MethodPut, "unregister": http.MethodDelete}[args[len(args)-1]]
		var answer []byte
		for _, body := range batch {
			var err error
			answer, err = egress.SendRegistration(context.Background(), registrations, method, body)
			if errors.Is(err, egress.ErrUnknownRun) {
				return fail("jidoka: the egress proxy does not know the run")
			}
			if err != nil {
				return fail(err.Error())
			}
		}
		_, _ = os.Stdout.Write(answer)
		return 0
	}
	if args[0] == "exec" {
		rest := args[1:]
		if rest[0] == "-i" {
			rest = rest[1:]
		}
		if pod = jobPath(state, rest[0]); !isRunning(pod) {
			return fail("the Pod is gone")
		}
	}
	volume := func(path string) string { return filepath.Join(pod, strings.TrimPrefix(path, "/")) }
	switch {
	case strings.HasPrefix(line, "get runtimeclass"), strings.HasPrefix(line, "get networkpolicy"):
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
	case strings.HasPrefix(line, "get pods -l job-name="):
		if name := strings.TrimPrefix(args[3], "job-name="); isRunning(jobPath(state, name)) {
			fmt.Printf(`{"items":[{"metadata":{"name":%q},"status":{"phase":"Pending","initContainerStatuses":[{"name":"prepare","state":{"running":{}}}]}}]}`, name)
		} else {
			fmt.Print(`{"items":[]}`)
		}
	case strings.HasPrefix(line, "get pod "):
		fmt.Print(`{"status":{"phase":"Running"}}`)
	case args[0] == "logs":
	case strings.HasSuffix(line, "-c prepare -- jidoka inside receive"), strings.HasSuffix(line, "-- jidoka inside access"):
		body, err := io.ReadAll(os.Stdin)
		if err != nil {
			return fail(err.Error())
		}
		receive := kuberunner.Receive
		if strings.HasSuffix(line, "access") {
			receive = kuberunner.ReceiveAccess
		}
		if err := receive(strings.NewReader(strings.ReplaceAll(string(body), "@"+fakeEgressHost, "@"+steps)), volume("/exchange")); err != nil {
			return fail(err.Error())
		}
	case strings.HasSuffix(line, "-c setup -- jidoka inside export"):
		if err := kuberunner.Export(os.Stdout, volume(kuberunner.SourceDirectory), volume(kuberunner.HomeDirectory)); err != nil {
			return fail(err.Error())
		}
	case strings.Contains(line, "-- test -f "):
		if _, err := os.Stat(volume(args[len(args)-1])); err != nil {
			return fail("not yet")
		}
	case strings.Contains(line, "-- cat "):
		body, err := os.ReadFile(volume(args[len(args)-1]))
		if err != nil {
			return fail(err.Error())
		}
		_, _ = os.Stdout.Write(body)
	case strings.Contains(line, "-- tail -c +"):
		start, err := strconv.ParseInt(strings.TrimPrefix(args[len(args)-2], "+"), 10, 64)
		if err != nil || start < 1 {
			return fail("bad tail offset")
		}
		body, err := os.ReadFile(volume(args[len(args)-1]))
		if err != nil {
			return fail(err.Error())
		}
		if offset := start - 1; offset < int64(len(body)) {
			_, _ = os.Stdout.Write(body[offset:])
		}
	case strings.HasPrefix(line, "delete job "):
		stopFakeJob(jobPath(state, args[2]))
	default:
		return fail("fake kubectl: unknown call: " + line)
	}
	return 0
}

func isRunning(directory string) bool {
	_, err := os.Stat(filepath.Join(directory, "pid"))
	return err == nil
}

type fakeJob struct {
	Metadata struct {
		Name string `json:"name"`
	} `json:"metadata"`
	Spec struct {
		Template struct {
			Spec struct {
				InitContainers []fakeJobContainer `json:"initContainers"`
				Containers     []fakeJobContainer `json:"containers"`
			} `json:"spec"`
		} `json:"template"`
	} `json:"spec"`
}

type fakeJobContainer struct {
	Name    string   `json:"name"`
	Image   string   `json:"image"`
	Command []string `json:"command"`
	Env     []struct {
		Name      string `json:"name"`
		ValueFrom *struct {
			SecretKeyRef struct {
				Name string `json:"name"`
				Key  string `json:"key"`
			} `json:"secretKeyRef"`
		} `json:"valueFrom"`
	} `json:"env"`
}

// credentials are the variables the manifest gives the container from the
// cluster's Secrets.
func (c fakeJobContainer) credentials(state string) ([]string, error) {
	var given []string
	read := func(name string) ([]string, error) {
		body, err := os.ReadFile(filepath.Join(state, "secret-"+name))
		return strings.Split(strings.TrimSpace(string(body)), "\n"), err
	}
	for _, each := range c.Env {
		if each.ValueFrom == nil {
			continue
		}
		entries, err := read(each.ValueFrom.SecretKeyRef.Name)
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			if value, ok := strings.CutPrefix(entry, each.ValueFrom.SecretKeyRef.Key+"="); ok {
				given = append(given, each.Name+"="+value)
			}
		}
	}
	return given, nil
}

func startFakeJob(state string) error {
	body, err := io.ReadAll(os.Stdin)
	if err != nil {
		return err
	}
	var job fakeJob
	if err := json.Unmarshal(body, &job); err != nil {
		return err
	}
	directory := jobPath(state, job.Metadata.Name)
	// The init container leaves an empty directory for the workspace.
	for _, volume := range []string{"exchange", kuberunner.SourceDirectory, kuberunner.HomeDirectory} {
		if err := os.MkdirAll(filepath.Join(directory, volume), 0o700); err != nil {
			return err
		}
	}
	if err := os.WriteFile(filepath.Join(directory, "manifest.json"), body, 0o600); err != nil {
		return err
	}
	binary, err := os.Executable()
	if err != nil {
		return err
	}
	log, err := os.Create(filepath.Join(directory, "pod.log"))
	if err != nil {
		return err
	}
	pod := exec.Command(binary)
	pod.Env = []string{"JIDOKA_TEST_ROLE=pod", "FAKE_KUBE_STATE=" + state, "FAKE_KUBE_JOB=" + directory, "PATH=" + os.Getenv("PATH")}
	pod.Stdout, pod.Stderr = log, log
	pod.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := pod.Start(); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(directory, "pid"), []byte(strconv.Itoa(pod.Process.Pid)), 0o600)
}

func stopFakeJob(directory string) {
	body, err := os.ReadFile(filepath.Join(directory, "pid"))
	if err != nil {
		return
	}
	defer os.Remove(filepath.Join(directory, "pid"))
	pid, _ := strconv.Atoi(string(body))
	_ = syscall.Kill(pid, syscall.SIGTERM)
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if syscall.Kill(pid, 0) != nil {
			return
		}
	}
	_ = syscall.Kill(-pid, syscall.SIGKILL)
}

// fakePod runs the containers of a Pod one after another, each a process with
// only the credentials the manifest gives it. The first copies the warm
// workspace of the image it runs, when the manifest has one.
func fakePod() int {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
	defer stop()
	state, directory := os.Getenv("FAKE_KUBE_STATE"), os.Getenv("FAKE_KUBE_JOB")
	if err := runFakePod(ctx, state, directory); err != nil && ctx.Err() == nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

func runFakePod(ctx context.Context, state, directory string) error {
	body, err := os.ReadFile(filepath.Join(directory, "manifest.json"))
	if err != nil {
		return err
	}
	var job fakeJob
	if err := json.Unmarshal(body, &job); err != nil {
		return err
	}
	spec := job.Spec.Template.Spec
	if first := spec.InitContainers[0]; first.Name == "warm" {
		if err := unpackWarmImage(first.Image, directory); err != nil {
			return err
		}
		if err := kuberunner.CopyWarm(ctx, filepath.Join(directory, "exchange"), filepath.Join(directory, kuberunner.SourceDirectory), filepath.Join(directory, kuberunner.HomeDirectory), filepath.Join(directory, kuberunner.WarmDirectory)); err != nil {
			return err
		}
		spec.InitContainers = spec.InitContainers[1:]
	}
	// prepare waits for the request. The fake has no network to probe.
	for ready := filepath.Join(directory, "exchange", "ready"); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(ready); err == nil {
			break
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	binary, err := os.Executable()
	if err != nil {
		return err
	}
	for _, each := range append(spec.InitContainers[1:], spec.Containers...) {
		credentials, err := each.credentials(state)
		if err != nil {
			return err
		}
		container := exec.CommandContext(ctx, binary)
		container.Cancel = func() error { return container.Process.Signal(syscall.SIGTERM) }
		container.Env = append([]string{"JIDOKA_TEST_ROLE=container", "FAKE_KUBE_COMMAND=" + strings.Join(each.Command, " "), "FAKE_KUBE_JOB=" + directory, "PATH=" + os.Getenv("PATH")}, credentials...)
		container.Stdout, container.Stderr = os.Stdout, os.Stderr
		if err := container.Run(); err != nil {
			return fmt.Errorf("container %s: %w", each.Name, err)
		}
	}
	return nil
}

// unpackWarmImage pulls the image and unpacks its last layer into directory,
// where it stands for the image's file system.
func unpackWarmImage(reference, directory string) error {
	parsed, err := name.ParseReference(reference)
	if err != nil {
		return err
	}
	image, err := remote.Image(parsed)
	if err != nil {
		return err
	}
	layers, err := image.Layers()
	if err != nil {
		return err
	}
	content, err := layers[len(layers)-1].Uncompressed()
	if err != nil {
		return err
	}
	defer content.Close()
	unpack := exec.Command("tar", "-xpf", "-", "-C", directory)
	unpack.Stdin, unpack.Stderr = content, os.Stderr
	return unpack.Run()
}

func fakeContainer() int {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
	defer stop()
	directory := os.Getenv("FAKE_KUBE_JOB")
	exchange, source, home := filepath.Join(directory, "exchange"), filepath.Join(directory, kuberunner.SourceDirectory), filepath.Join(directory, kuberunner.HomeDirectory)
	var err error
	switch command := os.Getenv("FAKE_KUBE_COMMAND"); command {
	case "jidoka inside run":
		err = kuberunner.Inside(ctx, exchange, source, home)
	case "jidoka inside clone":
		err = kuberunner.Clone(ctx, exchange, source, runner.WarmCloner{})
	case "jidoka inside setup":
		err = kuberunner.SetUp(ctx, exchange, source, home)
	default:
		err = fmt.Errorf("unknown command %q", command)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

// fakeRegistry is an image registry that holds a runner image for this
// machine's architecture. It returns the registry's host and the image.
func fakeRegistry(t *testing.T) (host, image string) {
	t.Helper()
	server := httptest.NewServer(registry.New(registry.Logger(log.New(io.Discard, "", 0))))
	t.Cleanup(server.Close)
	host = strings.TrimPrefix(server.URL, "http://")
	base, err := mutate.ConfigFile(empty.Image, &v1.ConfigFile{OS: "linux", Architecture: runtime.GOARCH})
	if err != nil {
		t.Fatal(err)
	}
	tag, err := name.NewTag(host + "/runner:latest")
	if err != nil {
		t.Fatal(err)
	}
	if err := remote.Write(tag, base); err != nil {
		t.Fatal(err)
	}
	digest, err := base.Digest()
	if err != nil {
		t.Fatal(err)
	}
	return host, host + "/runner@" + digest.String()
}
