package cli

import (
	"bufio"
	"bytes"
	"context"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/internal/config"
	"github.com/LeonBerner/tsune/internal/fakegh"
)

func stateFileOf(configPath string) string {
	return filepath.Join(filepath.Dir(configPath), "state", "control-plane.json")
}

func lockFile(t *testing.T, path string, how int) (unlock func()) {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close() })
	if err := syscall.Flock(int(file.Fd()), how|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	return func() { _ = file.Close() }
}

type runningStart struct {
	url  string
	stop context.CancelFunc
	done chan int
	log  *listenNotifier
}

func startInBackground(t *testing.T, configPath string) *runningStart {
	t.Helper()
	return startWith(t, "--config="+configPath)
}

func startWith(t *testing.T, flags ...string) *runningStart {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	s := &runningStart{stop: cancel, done: make(chan int, 1), log: newListenNotifier()}
	go func() {
		s.done <- Execute(ctx, append([]string{"start"}, flags...), strings.NewReader(""), io.Discard, s.log, "test")
	}()
	t.Cleanup(cancel)
	select {
	case s.url = <-s.log.ready:
	case code := <-s.done:
		t.Fatalf("start ended with code %d: %s", code, s.log)
	case <-time.After(15 * time.Second):
		t.Fatal("start did not listen")
	}
	return s
}

func (s *runningStart) wait(t *testing.T) {
	t.Helper()
	s.stop()
	if code := <-s.done; code != 0 {
		t.Fatalf("start ended with code %d: %s", code, s.log)
	}
}

func wantNoControlPlane(t *testing.T, configPath string) {
	t.Helper()
	code, output := runLocalReload(t, configPath)
	for _, want := range []string{"no control plane runs", filepath.Dir(configPath), "tsune start", "--url"} {
		if code == 0 || !strings.Contains(output, want) {
			t.Errorf("code = %d, output = %q; want it to say %q", code, output, want)
		}
	}
}

func TestACommandTrustsNoStateFileWithoutALiveServer(t *testing.T) {
	for name, leave := range map[string]func(t *testing.T, path, url string){
		"no file":                         func(*testing.T, string, string) {},
		"a file that nobody holds":        func(t *testing.T, path, url string) { writeState(t, path, url) },
		"a file that another client asks": func(t *testing.T, path, url string) { writeState(t, path, url); lockFile(t, path, syscall.LOCK_SH) },
		"a link to a file that a server holds": func(t *testing.T, path, url string) {
			target := filepath.Join(t.TempDir(), "elsewhere.json")
			writeState(t, target, url)
			lockFile(t, target, syscall.LOCK_EX)
			if err := os.Symlink(target, path); err != nil {
				t.Fatal(err)
			}
		},
		"a pipe, whose lock macOS refuses for another reason": func(t *testing.T, path, url string) {
			if err := syscall.Mkfifo(path, 0o600); err != nil {
				t.Fatal(err)
			}
			pipe, err := os.OpenFile(path, os.O_RDWR, 0)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = pipe.Close() })
			fmt.Fprintf(pipe, "{\"url\":%q}\n", url)
		},
	} {
		for source, variable := range map[string]string{"the file": "", "TSUNE_TOKEN": "mine"} {
			t.Run(name+" with the token of "+source, func(t *testing.T) {
				clearServerVariables(t)
				t.Setenv("TSUNE_TOKEN", variable)
				t.Setenv(config.ListenEnv, "")
				other := serveReload(t, nil)
				directory := t.TempDir()
				configPath := writeConfigFile(t, directory, "config.yaml", "server:\n  listen: "+other.Listener.Addr().String()+"\n  database: jobs.db\ngithub:\n  handle: bot\n")
				writeConfigFile(t, directory, "state/commands.token", "mch_local\n")
				leave(t, stateFileOf(configPath), other.URL)

				wantNoControlPlane(t, configPath)

				if calls := other.seen(); len(calls) != 0 {
					t.Errorf("a program at that address got %+v, want nothing", calls)
				}
			})
		}
	}
}

func writeState(t *testing.T, path, url string) {
	t.Helper()
	if err := os.WriteFile(path, fmt.Appendf(nil, "{\"url\":%q}\n", url), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestStartReplacesTheStateFileSoThatNoLockCoversAnOldAddress(t *testing.T) {
	clearServerVariables(t)
	fakegh.Install(t, "tsune-bot")
	configPath := writeStartConfig(t)
	path := stateFileOf(configPath)
	if err := os.Mkdir(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	writeState(t, path, "http://127.0.0.1:1")
	lockFile(t, path, syscall.LOCK_SH)
	old, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()

	server := startInBackground(t, configPath)

	before, err := old.Stat()
	if err != nil {
		t.Fatal(err)
	}
	after, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if os.SameFile(before, after) {
		t.Error("start wrote the address into the old file, so for a moment its lock covers the old address")
	}
	if !after.Mode().IsRegular() || after.Mode().Perm() != 0o600 {
		t.Errorf("the state file has mode %v, want a file of mode 600", after.Mode())
	}
	if body, err := io.ReadAll(old); err != nil || string(body) != "{\"url\":\"http://127.0.0.1:1\"}\n" {
		t.Errorf("the old file holds %q, err = %v; want what it held", body, err)
	}
	if code, output := runLocalReload(t, configPath); code != 0 {
		t.Errorf("code = %d, output = %q; want the reload to reach the server at %s", code, output, server.url)
	}
	server.wait(t)
}

func TestTheStateFileStopsCountingBeforeThePortIsFree(t *testing.T) {
	t.Run("on loopback", func(t *testing.T) { stopWithAnOpenRequest(t, "127.0.0.1:0") })
	t.Run("on a wildcard", func(t *testing.T) {
		skipUnlessAPortMayFaceTheNetwork(t)
		stopWithAnOpenRequest(t, "0.0.0.0:0")
	})
}

func stopWithAnOpenRequest(t *testing.T, listen string) {
	t.Helper()
	clearServerVariables(t)
	fakegh.Install(t, "tsune-bot")
	configPath := writeStartConfigOn(t, listen)
	server := startInBackground(t, configPath)
	address := recordedAddress(t, configPath, "http://")
	held, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	if err := held.SetReadDeadline(time.Now().Add(15 * time.Second)); err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(held, "POST %s HTTP/1.1\r\nHost: %s\r\nContent-Type: application/json\r\nContent-Length: 2\r\nExpect: 100-continue\r\n\r\n", getServerPath, address)
	if line, err := bufio.NewReader(held).ReadString('\n'); err != nil || !strings.Contains(line, "100") {
		t.Fatalf("the server answered %q, err = %v; want it to wait for the body", line, err)
	}

	server.stop()
	for {
		free, err := net.Listen("tcp", address)
		if err == nil {
			defer free.Close()
			break
		}
		if !errors.Is(err, syscall.EADDRINUSE) {
			t.Fatal(err)
		}
		time.Sleep(time.Millisecond)
	}
	select {
	case <-server.done:
		t.Fatal("start ended while a request was open, so the test proves nothing")
	default:
	}

	wantNoControlPlane(t, configPath)

	_ = held.Close()
	server.wait(t)
	wantNoControlPlane(t, configPath)
}

var wildcards = []string{"0.0.0.0", "[::]", ""}

const wildcardEnv = "TSUNE_TEST_WILDCARD"

func skipUnlessAPortMayFaceTheNetwork(t *testing.T) {
	t.Helper()
	if os.Getenv(wildcardEnv) != "1" && os.Getenv("GITHUB_ACTIONS") != "true" {
		t.Skipf("set %s=1 to run this. It opens a port to the network for a moment. CI runs it", wildcardEnv)
	}
}

func TestTheRecordedAddressIsAlwaysOneAddress(t *testing.T) {
	for listening, want := range map[string]string{
		"0.0.0.0:80":      "http://127.0.0.1:80",
		"[::]:80":         "http://127.0.0.1:80",
		":80":             "http://127.0.0.1:80",
		"127.0.0.1:80":    "http://127.0.0.1:80",
		"[::1]:80":        "http://[::1]:80",
		"192.0.2.1:80":    "http://192.0.2.1:80",
		"[2001:db8::]:80": "http://[2001:db8::]:80",
	} {
		if got := controlPlaneURL(listening, false); got != want {
			t.Errorf("a server on %s records %s, want %s", listening, got, want)
		}
		if got, want := controlPlaneURL(listening, true), strings.Replace(want, "http:", "https:", 1); got != want {
			t.Errorf("a server with TLS on %s records %s, want %s", listening, got, want)
		}
	}
}

func writeStartConfigOn(t *testing.T, listen string, settings ...string) string {
	t.Helper()
	t.Setenv(config.ListenEnv, "")
	configPath := writeStartConfig(t)
	body, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	lines := append([]string{fmt.Sprintf("listen: %q", listen), "public_url: http://localhost"}, settings...)
	return writeConfigFile(t, filepath.Dir(configPath), "config.yaml", strings.Replace(string(body), "listen: 127.0.0.1:0", strings.Join(lines, "\n  "), 1))
}

func recordedAddress(t *testing.T, configPath, scheme string) string {
	t.Helper()
	recorded, err := readControlPlaneURL(configPath)
	if err != nil {
		t.Fatal(err)
	}
	address, found := strings.CutPrefix(recorded, scheme)
	if !found {
		t.Fatalf("the state file holds %q, want the scheme %s", recorded, scheme)
	}
	return address
}

func TestNoOtherProgramCanTakeTheRecordedAddressOfALiveServer(t *testing.T) {
	clearServerVariables(t)
	fakegh.Install(t, "tsune-bot")
	for _, host := range append([]string{"127.0.0.1", "[::1]"}, wildcards...) {
		t.Run("listen on "+host, func(t *testing.T) {
			if slices.Contains(wildcards, host) {
				skipUnlessAPortMayFaceTheNetwork(t)
			}
			configPath := writeStartConfigOn(t, host+":0")
			server := startInBackground(t, configPath)
			address := recordedAddress(t, configPath, "http://")
			if slices.Contains(wildcards, host) && !strings.HasPrefix(address, "127.0.0.1:") {
				t.Errorf("the state file names %s, want 127.0.0.1, which every machine and container has", address)
			}
			if server.url != "http://"+address {
				t.Errorf("start says that it listens on %s, but the state file names %s", server.url, address)
			}

			if other, err := net.Listen("tcp", address); err == nil {
				_ = other.Close()
				t.Errorf("another program can take %s while the server lives, and the commands send their token there", address)
			} else if !errors.Is(err, syscall.EADDRINUSE) {
				t.Fatal(err)
			}
			if code, output := runLocalReload(t, configPath); code != 0 {
				t.Errorf("code = %d, output = %q; want the reload to reach the server", code, output)
			}

			server.wait(t)
			after, err := net.Listen("tcp", address)
			if err != nil {
				t.Fatalf("the server still holds an address after its end: %v", err)
			}
			_ = after.Close()
		})
	}
}

func TestAServerOnAWildcardDoesNotStartWhenAnotherProgramHasTheLoopbackAddress(t *testing.T) {
	skipUnlessAPortMayFaceTheNetwork(t)
	clearServerVariables(t)
	fakegh.Install(t, "tsune-bot")
	for _, host := range wildcards {
		t.Run("listen on "+host, func(t *testing.T) {
			other, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer other.Close()
			_, port, err := net.SplitHostPort(other.Addr().String())
			if err != nil {
				t.Fatal(err)
			}
			configPath := writeStartConfigOn(t, host+":"+port)
			ctx, stop := context.WithCancel(t.Context())
			defer stop()
			log := newListenNotifier()
			done := make(chan int, 1)
			go func() {
				done <- Execute(ctx, []string{"start", "--config=" + configPath}, strings.NewReader(""), io.Discard, log, "test")
			}()

			select {
			case url := <-log.ready:
				stop()
				<-done
				t.Fatalf("start listens and names %s, but another program has 127.0.0.1:%s", url, port)
			case code := <-done:
				named := ":" + port
				if runtime.GOOS == "darwin" {
					named = other.Addr().String()
				}
				if output := log.String(); code == 0 || !strings.Contains(output, named) || !strings.Contains(output, "address already in use") {
					t.Errorf("code = %d, output = %q; want it to say that %s is in use", code, output, named)
				}
			case <-time.After(15 * time.Second):
				t.Fatal("start neither listened nor ended")
			}
			if _, err := os.Lstat(stateFileOf(configPath)); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("the start that failed left a state file, err = %v", err)
			}
		})
	}
}

func TestAServerOnAWildcardSpeaksTLSAtTheRecordedAddress(t *testing.T) {
	skipUnlessAPortMayFaceTheNetwork(t)
	clearServerVariables(t)
	fakegh.Install(t, "tsune-bot")
	issuer := httptest.NewTLSServer(http.NotFoundHandler())
	defer issuer.Close()
	pair := issuer.TLS.Certificates[0]
	key, err := x509.MarshalPKCS8PrivateKey(pair.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	directory := t.TempDir()
	certPath := writeConfigFile(t, directory, "cert.pem", string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: pair.Certificate[0]})))
	keyPath := writeConfigFile(t, directory, "key.pem", string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key})))
	configPath := writeStartConfigOn(t, "0.0.0.0:0", "tls_cert: "+certPath, "tls_key: "+keyPath)
	server := startInBackground(t, configPath)

	client := issuer.Client()
	client.Timeout = 15 * time.Second
	response, err := client.Get("https://" + recordedAddress(t, configPath, "https://") + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Errorf("status = %d, want 200", response.StatusCode)
	}
	server.wait(t)
}

func TestAStartOrAStopLeavesTheAddressOfAnotherLiveServer(t *testing.T) {
	clearServerVariables(t)
	fakegh.Install(t, "tsune-bot")
	configPath := writeStartConfig(t)
	first := startInBackground(t, configPath)

	t.Setenv(config.ListenEnv, strings.TrimPrefix(first.url, "http://"))
	if code, output := run(t, "start", "--config="+configPath); code == 0 || !strings.Contains(output, "address already in use") {
		t.Fatalf("code = %d, output = %q; want the port in use", code, output)
	}
	t.Setenv(config.ListenEnv, "127.0.0.1:0")
	if code, output := runLocalReload(t, configPath, "--url="+first.url); code != 0 {
		t.Errorf("code = %d, output = %q; want the first server after a start that failed", code, output)
	}

	second := startInBackground(t, configPath)
	first.wait(t)
	if code, output := runLocalReload(t, configPath, "--url="+second.url); code != 0 {
		t.Errorf("code = %d, output = %q; want the second server after the first one stopped", code, output)
	}
	second.wait(t)
}

type childOnListen struct {
	bytes.Buffer
	child *exec.Cmd
}

func (w *childOnListen) Write(body []byte) (int, error) {
	written, err := w.Buffer.Write(body)
	if w.child == nil && strings.Contains(w.String(), "listening on") {
		w.child = exec.Command("sleep", "60")
		if err := w.child.Start(); err != nil {
			return 0, err
		}
		fmt.Printf("child %d\n", w.child.Process.Pid)
	}
	return written, err
}

const serverWithAChildEnv = "TSUNE_TEST_SERVER_WITH_A_CHILD"

func TestServerWithAChildHelper(t *testing.T) {
	configPath := os.Getenv(serverWithAChildEnv)
	if configPath == "" {
		return
	}
	Execute(t.Context(), []string{"start", "--config=" + configPath}, strings.NewReader(""), io.Discard, &childOnListen{}, "test")
}

func TestAfterACrashAProgramAtTheOldPortGetsNothing(t *testing.T) {
	clearServerVariables(t)
	fakegh.Install(t, "tsune-bot")
	configPath := writeStartConfig(t)
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	server := exec.CommandContext(t.Context(), binary, "-test.run=^TestServerWithAChildHelper$")
	server.Env = append(os.Environ(), serverWithAChildEnv+"="+configPath)
	stdout, err := server.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(stdout).ReadString('\n')
	child, parseErr := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(line, "child ")))
	if err := errors.Join(err, parseErr); err != nil {
		t.Fatalf("the server printed %q: %v", line, err)
	}
	t.Cleanup(func() { _ = syscall.Kill(child, syscall.SIGKILL) })
	if code, output := runLocalReload(t, configPath); code != 0 {
		t.Fatalf("code = %d, output = %q; want the reload to work while the server lives", code, output)
	}
	address, err := readControlPlaneURL(configPath)
	if err != nil {
		t.Fatal(err)
	}

	if err := server.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = server.Wait()
	if err := syscall.Kill(child, 0); err != nil {
		t.Fatalf("the child of the server ended too, so the test proves nothing: %v", err)
	}
	listener, err := net.Listen("tcp", strings.TrimPrefix(address, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	impostor := recordCallsOn(t, listener, reloadHandler(nil))

	wantNoControlPlane(t, configPath)
	if code, output := runLocalReload(t, configPath, "--url="+address); code == 0 || !strings.Contains(output, "--token") {
		t.Errorf("code = %d, output = %q; want it to ask for a token for the address that the person gave", code, output)
	}
	if calls := impostor.seen(); len(calls) != 0 {
		t.Errorf("the program at the old port got %+v, want nothing", calls)
	}

	next := startInBackground(t, configPath)
	if code, output := runLocalReload(t, configPath); code != 0 {
		t.Errorf("code = %d, output = %q; want the next start to count", code, output)
	}
	next.wait(t)
}

func TestAStartThatCannotWriteTheStateFileSaysSo(t *testing.T) {
	fakegh.Install(t, "tsune-bot")
	configPath := writeStartConfig(t)
	path := stateFileOf(configPath)
	writeConfigFile(t, filepath.Dir(configPath), "state/control-plane.json/keep", "")

	logs := startAndStop(t, configPath)

	if !slices.ContainsFunc(strings.Split(logs, "\n"), func(line string) bool {
		return strings.Contains(line, "tsune: warning: ") && strings.Contains(line, path)
	}) {
		t.Errorf("the log does not warn about %s, and no command can find the server:\n%s", path, logs)
	}
}

func TestAWaitGoesOnWhenTheServerOfThisMachineRestarts(t *testing.T) {
	clearServerVariables(t)
	unlock := func() {}
	server := serveEvalLooks(t, func(ctx context.Context) (*tsunev1.GetEvalResponse, error) {
		unlock()
		return evalGoingLook(ctx)
	}, evalDoneLook)
	configPath := writeStateFiles(t, "", "mch_local")
	writeState(t, stateFileOf(configPath), server.URL)
	unlock = lockFile(t, stateFileOf(configPath), syscall.LOCK_EX)
	stderr := &writeHook{on: "asking again", do: func() { lockFile(t, stateFileOf(configPath), syscall.LOCK_EX) }}
	var stdout bytes.Buffer

	code := Execute(t.Context(), []string{"eval", "report", "--wait", "--config=" + configPath, "9c1e"}, strings.NewReader(""), &stdout, stderr, "test")

	if code != 0 || !strings.Contains(stdout.String(), "done → pr_ready") || !strings.Contains(stderr.String(), "no control plane runs") {
		t.Errorf("code = %d, stdout = %q, stderr = %q; want the wait to go on", code, stdout.String(), stderr.String())
	}
}

func TestAWaitGoesOnWhenTheSettingsAreAwayDuringARestart(t *testing.T) {
	clearServerVariables(t)
	stop := func() {}
	server := serveEvalLooks(t, func(ctx context.Context) (*tsunev1.GetEvalResponse, error) {
		stop()
		return evalGoingLook(ctx)
	}, evalDoneLook)
	configPath := writeStateFiles(t, "", "mch_local")
	writeState(t, stateFileOf(configPath), server.URL)
	unlock := lockFile(t, stateFileOf(configPath), syscall.LOCK_EX)
	move := func(from, to string) {
		if err := os.Rename(from, to); err != nil {
			t.Error(err)
		}
	}
	stop = func() {
		unlock()
		move(configPath, configPath+".away")
	}
	stderr := &writeHook{on: "asking again", do: func() {
		move(configPath+".away", configPath)
		lockFile(t, stateFileOf(configPath), syscall.LOCK_EX)
	}}
	var stdout bytes.Buffer

	code := Execute(t.Context(), []string{"eval", "report", "--wait", "--config=" + configPath, "9c1e"}, strings.NewReader(""), &stdout, stderr, "test")

	if code != 0 || !strings.Contains(stdout.String(), "done → pr_ready") || !strings.Contains(stderr.String(), configPath) {
		t.Errorf("code = %d, stdout = %q, stderr = %q; want the wait to go on", code, stdout.String(), stderr.String())
	}
}

type writeHook struct {
	bytes.Buffer
	on string
	do func()
}

func (w *writeHook) Write(body []byte) (int, error) {
	if w.do != nil && strings.Contains(string(body), w.on) {
		w.do()
		w.do = nil
	}
	return w.Buffer.Write(body)
}

func TestAWrongCertificateStopsTheStartBeforeAnyAddressIsPublished(t *testing.T) {
	fakegh.Install(t, "tsune-bot")
	directory := t.TempDir()
	broken := writeConfigFile(t, directory, "broken.pem", "no certificate\n")
	configPath := writeStartConfigOn(t, "127.0.0.1:0", "tls_cert: "+broken, "tls_key: "+broken)
	var stderr bytes.Buffer

	code := Execute(t.Context(), []string{"start", "--config=" + configPath}, strings.NewReader(""), io.Discard, &stderr, "test")

	if code == 0 || !strings.Contains(stderr.String(), "server.tls_cert") || strings.Contains(stderr.String(), "listening on") {
		t.Errorf("code = %d, stderr = %q; want the wrong certificate named and no address", code, stderr.String())
	}
	if _, err := os.Lstat(stateFileOf(configPath)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the start that failed left a state file, err = %v", err)
	}
}
