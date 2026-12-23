package githubapp

import (
	"context"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeKey(t *testing.T, key *rsa.PrivateKey) (string, []byte) {
	t.Helper()
	body := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	path := filepath.Join(t.TempDir(), "app.pem")
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	return path, body
}

func shell(script string, args ...string) KeySource {
	return KeySource{Command: append([]string{"sh", "-c", script, "sh"}, args...)}
}

func TestLoadReadsPKCS1AndPKCS8Keys(t *testing.T) {
	key := testKey(t)
	pkcs8, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	for name, block := range map[string]*pem.Block{
		"pkcs1": {Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)},
		"pkcs8": {Type: "PRIVATE KEY", Bytes: pkcs8},
	} {
		path := filepath.Join(t.TempDir(), name+".pem")
		if err := os.WriteFile(path, pem.EncodeToMemory(block), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := Load(t.Context(), 1, KeySource{File: path}); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

func TestLoadRejectsAFileThatIsNotAKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "key.pem")
	for body, want := range map[string]string{
		"not a key":                          "not in PEM format",
		strings.Repeat("a", maxKeyBytes+100): "larger than",
	} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := Load(t.Context(), 1, KeySource{File: path}); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("error = %v, want %q", err, want)
		}
	}
	if _, _, err := Load(t.Context(), 1, KeySource{File: filepath.Join(t.TempDir(), "missing.pem")}); err == nil {
		t.Fatal("a missing key file loaded")
	}
}

func TestLoadRunsTheKeyCommandOnceInItsDirectory(t *testing.T) {
	key := testKey(t)
	path, body := writeKey(t, key)
	directory := filepath.Dir(path)
	source := shell("echo run >> runs && cat app.pem")
	source.Directory = directory
	app, hash, err := Load(t.Context(), 1, source)
	if err != nil {
		t.Fatal(err)
	}
	if !app.key.Equal(key) || hash != sha256.Sum256(body) {
		t.Fatal("the app has another key, or the hash is of other bytes")
	}
	if runs, err := os.ReadFile(filepath.Join(directory, "runs")); err != nil || string(runs) != "run\n" {
		t.Fatalf("runs = %q, err = %v", runs, err)
	}
}

func TestLoadGivesTheKeyCommandItsArgumentsWithNoShell(t *testing.T) {
	path, _ := writeKey(t, testKey(t))
	odd := filepath.Join(filepath.Dir(path), "$HOME; a 'key'.pem")
	if err := os.Rename(path, odd); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Load(t.Context(), 1, KeySource{Command: []string{"cat", odd}}); err != nil {
		t.Fatal(err)
	}
}

func TestLoadSaysWhyAKeyCommandFailedButNotWhatItPrinted(t *testing.T) {
	for name, test := range map[string]struct {
		source KeySource
		want   string
	}{
		"a failure":         {shell("echo hunter2; echo hunter2 >&2; exit 3"), "exit status 3"},
		"no output":         {shell("true"), "printed nothing"},
		"no key":            {shell("echo hunter2"), "not in PEM format"},
		"too much output":   {shell("while :; do echo hunter2hunter2hunter2; done"), "larger than"},
		"a missing program": {KeySource{Command: []string{"jidoka-no-such-program"}}, "executable file not found"},
	} {
		t.Run(name, func(t *testing.T) {
			app, _, err := Load(t.Context(), 1, test.source)
			if app != nil || err == nil || !strings.Contains(err.Error(), test.want) || !strings.Contains(err.Error(), test.source.Command[0]) {
				t.Fatalf("error = %v, want %q", err, test.want)
			}
			if strings.Contains(err.Error(), "hunter2") {
				t.Fatalf("the output leaked: %v", err)
			}
		})
	}
}

func TestLoadStopsAKeyCommandWhenItsContextEnds(t *testing.T) {
	ctx, cancel := context.WithCancelCause(t.Context())
	stopped := errors.New("stopped by the test")
	cancel(stopped)
	if _, _, err := Load(ctx, 1, KeySource{Command: []string{"sleep", "60"}}); !errors.Is(err, stopped) {
		t.Fatalf("error = %v", err)
	}
}
