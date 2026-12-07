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
