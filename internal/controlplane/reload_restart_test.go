package controlplane

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/fakegh"
)

func TestReloadTreatsPublicURLTrustedProxiesAndAuthAsRestartOnly(t *testing.T) {
	fakegh.Install(t, testConfig().GitHub.Handle)
	dir := t.TempDir()
	factoryDir := filepath.Join(dir, "factory")
	if err := os.MkdirAll(filepath.Join(factoryDir, "pipelines"), 0o755); err != nil {
		t.Fatal(err)
	}
	pipelineYAML := "description: test pipeline\nsteps:\n  - name: work\n    run: \"true\"\n"
	if err := os.WriteFile(filepath.Join(factoryDir, "pipelines", "default.yaml"), []byte(pipelineYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dir, "config.yaml")
	initial := "server:\n  listen: 127.0.0.1:7331\n  factory: factory\n  public_url: http://127.0.0.1:7331\ngithub:\n  handle: jidoka-bot\n"
	if err := os.WriteFile(cfgPath, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}
	loadedCfg, err := config.LoadConfig(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	db, err := database.Open(filepath.Join(dir, "jobs.db"))
	if err != nil {
		t.Fatal(err)
	}
	stores := storesOn(t, db)
	stores.Workflows = filepath.Join(dir, "jobs.db")
	t.Cleanup(func() { _ = db.Close() })
	srv, err := New(loadedCfg, stores, testFactory(), "v1.2.3", io.Discard)
	if err != nil {
		t.Fatal(err)
	}

	updated := "server:\n  listen: 127.0.0.1:7331\n  factory: factory\n  public_url: https://jidoka.example.com\n  trusted_proxies: [10.0.0.2]\nauth:\n  disable_token_signin: true\n  github:\n    enabled: true\ngithub:\n  handle: jidoka-bot\n"
	if err := os.WriteFile(cfgPath, []byte(updated), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := srv.Reload(t.Context())
	if err != nil {
		t.Fatalf("Reload failed: %v", err)
	}
	joined := strings.Join(res.RestartNeeded, ",")
	for _, want := range []string{"server.public_url", "server.trusted_proxies", "auth"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("RestartNeeded = %v, missing %q", res.RestartNeeded, want)
		}
	}
	effective := srv.state().config
	if effective.Server.PublicURL != "http://127.0.0.1:7331" || len(effective.Server.TrustedProxies) != 0 || effective.Auth.GitHub.Enabled || !effective.Auth.TokenSigninEnabled() {
		t.Fatalf("restart-only auth/proxy settings leaked into effective config: %+v", effective)
	}
}

func TestReloadTreatsNotifyWebhookAsRestartOnly(t *testing.T) {
	fakegh.Install(t, testConfig().GitHub.Handle)
	dir := t.TempDir()
	factoryDir := filepath.Join(dir, "factory")
	if err := os.MkdirAll(filepath.Join(factoryDir, "pipelines"), 0o755); err != nil {
		t.Fatal(err)
	}
	pipelineYAML := "description: test pipeline\nsteps:\n  - name: work\n    run: \"true\"\n"
	if err := os.WriteFile(filepath.Join(factoryDir, "pipelines", "default.yaml"), []byte(pipelineYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dir, "config.yaml")
	initial := "server:\n  listen: 127.0.0.1:7331\n  factory: factory\ngithub:\n  handle: jidoka-bot\nnotify:\n  webhook: https://hooks.example.com/old-secret\n"
	if err := os.WriteFile(cfgPath, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}
	loadedCfg, err := config.LoadConfig(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	stores := openTestStores(t)
	srv, err := New(loadedCfg, stores, testFactory(), "v1.2.3", io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	updated := "server:\n  listen: 127.0.0.1:7331\n  factory: factory\ngithub:\n  handle: jidoka-bot\nnotify:\n  webhook: https://hooks.example.com/new-secret\n"
	if err := os.WriteFile(cfgPath, []byte(updated), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := srv.Reload(t.Context())
	if err != nil {
		t.Fatalf("Reload failed: %v", err)
	}
	joined := strings.Join(res.RestartNeeded, ",")
	if !strings.Contains(joined, "notify.webhook") || strings.Contains(joined, "new-secret") {
		t.Fatalf("RestartNeeded = %v, want notify.webhook without URL", res.RestartNeeded)
	}
	if srv.state().config.Notify.Webhook != "https://hooks.example.com/old-secret" {
		t.Fatalf("effective Notify.Webhook changed on reload: %q", srv.state().config.Notify.Webhook)
	}
}
