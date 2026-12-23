package controlplane

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/fakegh"
)

func telemetryConfig(t *testing.T, endpoint string) (config.Config, string) {
	t.Helper()
	dir := t.TempDir()
	factoryDir := filepath.Join(dir, "factory")
	if err := os.MkdirAll(filepath.Join(factoryDir, "pipelines"), 0o755); err != nil {
		t.Fatal(err)
	}
	pipeline := "description: test pipeline\nsteps:\n  - name: work\n    run: \"true\"\n"
	if err := os.WriteFile(filepath.Join(factoryDir, "pipelines", "default.yaml"), []byte(pipeline), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "config.yaml")
	body := "server:\n  listen: 127.0.0.1:7331\n  factory: factory\ngithub:\n  handle: jidoka-bot\n"
	if endpoint != "" {
		body += "telemetry:\n  otlp_endpoint: " + endpoint + "\n"
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := config.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	return loaded, path
}

func TestReloadTreatsTheOTLPEndpointAsRestartOnly(t *testing.T) {
	fakegh.Install(t, testConfig().GitHub.Handle)
	loaded, path := telemetryConfig(t, "")
	stores := openTestStores(t)
	server, err := New(loaded, stores, testFactory(), "v1.2.3", io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(body, "telemetry:\n  otlp_endpoint: http://127.0.0.1:4318\n"...), 0o600); err != nil {
		t.Fatal(err)
	}

	result, err := server.Reload(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(result.RestartNeeded, ","), "telemetry.otlp_endpoint") {
		t.Errorf("RestartNeeded = %v, want telemetry.otlp_endpoint", result.RestartNeeded)
	}
	if server.state().config.Telemetry.OTLPEndpoint != "" {
		t.Error("a reload turned traces on")
	}
}
