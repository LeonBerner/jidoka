package controlplane

import (
	"fmt"

	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/engine"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/traces/otlp"
)

// The exporter is nil when traces are off (ADR 0011).
func startTraces(telemetry config.Telemetry, store *jobstore.Store, version string) (engine.SpanExporter, error) {
	if telemetry.OTLPEndpoint == "" {
		return nil, nil
	}
	exporter, err := otlp.New(telemetry.OTLPEndpoint, version)
	if err != nil {
		return nil, fmt.Errorf("telemetry.otlp_endpoint: %w", err)
	}
	if store != nil {
		store.SetTracing(true)
	}
	return exporter, nil
}
