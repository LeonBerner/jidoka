package controlplane

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/LeonBerner/jidoka/internal/config"
)

func writeAppKey(t *testing.T) string {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "app.pem")
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func appConfig(t *testing.T, timeout string) config.Config {
	t.Helper()
	directory := t.TempDir()
	body := "github:\n  handle: jidoka-bot\n  app:\n    id: 7\n    private_key_file: " + writeAppKey(t) + "\n"
	if timeout != "" {
		body += "server:\n  run_timeout: " + timeout + "\n"
	}
	path := filepath.Join(directory, "config.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := config.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	return loaded
}

func TestReloadRunsTheKeyCommandAgainAndKeepsTheOldKeyWhenItFails(t *testing.T) {
	rf := newReloadFixture(t)
	keyPath := filepath.Join(rf.dir, "app.pem")
	useKey := func() {
		t.Helper()
		if err := os.Rename(writeAppKey(t), keyPath); err != nil {
			t.Fatal(err)
		}
	}
	reload := func(want ...string) {
		t.Helper()
		status, res, errMsg := rf.postReload(t, rf.token)
		if status != http.StatusOK || !slices.Equal(res.Changed, want) {
			t.Fatalf("reload = %d %+v err=%q, want %q", status, res, errMsg, want)
		}
	}
	useKey()
	original, err := os.ReadFile(rf.configPath)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, rf.configPath, strings.Replace(string(original), "github:\n", "github:\n  app:\n    id: 7\n    private_key_command: [sh, -c, \"echo run >> runs && cat app.pem\"]\n", 1))

	reload("github.app: enabled")
	reload()
	useKey()
	reload("github.app: updated")

	before := rf.server.state()
	if err := os.Remove(keyPath); err != nil {
		t.Fatal(err)
	}
	if status, _, errMsg := rf.postReload(t, rf.token); status != http.StatusBadRequest || !strings.Contains(errMsg, "private key from the command sh") {
		t.Fatalf("status = %d, err = %q", status, errMsg)
	}
	if after := rf.server.state(); after.app != before.app || after.appKeyHash != before.appKeyHash {
		t.Fatal("a failed key command replaced the app")
	}
	if runs, err := os.ReadFile(filepath.Join(rf.dir, "runs")); err != nil || strings.Count(string(runs), "run") != 4 {
		t.Fatalf("four reloads ran the command: %q, err = %v", runs, err)
	}
}
