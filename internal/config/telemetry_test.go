package config

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestTelemetryIsOffUnlessAnEndpointIsSet(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	writeTestFile(t, path, "")
	loaded, err := LoadConfig(path)
	if err != nil || loaded.Telemetry.OTLPEndpoint != "" {
		t.Fatalf("telemetry = %+v, err = %v, want it off", loaded.Telemetry, err)
	}

	writeTestFile(t, path, "telemetry:\n  otlp_endpoint: \"  https://otel.example.com:4318/prefix \"\n")
	loaded, err = LoadConfig(path)
	if err != nil || loaded.Telemetry.OTLPEndpoint != "https://otel.example.com:4318/prefix" {
		t.Fatalf("telemetry = %+v, err = %v", loaded.Telemetry, err)
	}
}

func TestTheOTLPEndpointMustBeAnHTTPURL(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	for _, endpoint := range []string{"localhost:4318", "ftp://otel.example.com", "http://", "grpc://x:4317"} {
		writeTestFile(t, path, "telemetry:\n  otlp_endpoint: "+endpoint+"\n")
		if _, err := LoadConfig(path); err == nil || !strings.Contains(err.Error(), "telemetry.otlp_endpoint") {
			t.Errorf("%q: err = %v, want one naming telemetry.otlp_endpoint", endpoint, err)
		}
	}
}

func TestMetricsAreOffUnlessAListenAddressIsSet(t *testing.T) {
	t.Setenv(MetricsTokenEnv, "secret")
	path := filepath.Join(t.TempDir(), "config.yaml")
	writeTestFile(t, path, "")
	loaded, err := LoadConfig(path)
	if err != nil || loaded.Telemetry.MetricsListen != "" || loaded.Telemetry.MetricsToken != "" {
		t.Fatalf("telemetry = %+v, err = %v, want metrics off", loaded.Telemetry, err)
	}

	writeTestFile(t, path, "telemetry:\n  metrics_listen: \" 127.0.0.1:9464 \"\n")
	loaded, err = LoadConfig(path)
	if err != nil || loaded.Telemetry.MetricsListen != "127.0.0.1:9464" {
		t.Fatalf("telemetry = %+v, err = %v", loaded.Telemetry, err)
	}
	if loaded.Telemetry.MetricsToken != "secret" {
		t.Errorf("MetricsToken = %q, want it from %s", loaded.Telemetry.MetricsToken, MetricsTokenEnv)
	}
}

func TestTheMetricsTokenNeverComesFromTheFile(t *testing.T) {
	t.Setenv(MetricsTokenEnv, "")
	path := filepath.Join(t.TempDir(), "config.yaml")
	writeTestFile(t, path, "telemetry:\n  metrics_listen: 127.0.0.1:9464\n  metrics_token: secret\n")
	if _, err := LoadConfig(path); err == nil {
		t.Fatal("a metrics_token key in the file loaded, want it refused")
	}
}

func TestTheMetricsListenerIsAnAddressOfItsOwn(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	for _, listen := range []string{"9464", "http://127.0.0.1:9464", "127.0.0.1:"} {
		writeTestFile(t, path, "telemetry:\n  metrics_listen: \""+listen+"\"\n")
		if _, err := LoadConfig(path); err == nil || !strings.Contains(err.Error(), "telemetry.metrics_listen") {
			t.Errorf("%q: err = %v, want one naming telemetry.metrics_listen", listen, err)
		}
	}
	writeTestFile(t, path, "server:\n  listen: 127.0.0.1:7331\ntelemetry:\n  metrics_listen: 127.0.0.1:7331\n")
	if _, err := LoadConfig(path); err == nil || !strings.Contains(err.Error(), "server.listen") {
		t.Errorf("err = %v, want the shared address refused", err)
	}
}
