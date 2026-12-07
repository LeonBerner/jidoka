package controlplane

import (
	"fmt"

	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/engine"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/traces/otlp"
)

// startTraces turns traces on when telemetry.otlp_endpoint is set (ADR 0011): the store gives
// each job it creates from now on a trace ID, and the returned exporter is the engine's. It
// returns no exporter when traces are off. The endpoint is read at startup, so a change to it
// needs a restart, not a reload.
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
