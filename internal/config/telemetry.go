package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
)

// MetricsTokenEnv holds the bearer token a scraper sends to the metrics
// listener. It is never read from config.yaml.
const MetricsTokenEnv = "JIDOKA_METRICS_TOKEN"

// Telemetry turns on OpenTelemetry traces, where each job becomes one trace
// sent to an OTLP/HTTP collector, and the metrics a scraper reads. The
// collector's headers, such as an API key, come from the standard
// OTEL_EXPORTER_OTLP_HEADERS variable and never from this file.
type Telemetry struct {
	// OTLPEndpoint is the collector's base URL, such as http://localhost:4318. Empty turns traces off.
	OTLPEndpoint string `yaml:"otlp_endpoint"`
	// MetricsListen is the address of a listener of its own that serves
	// GET /metrics, such as 127.0.0.1:9464. Empty opens none.
	MetricsListen string `yaml:"metrics_listen"`
	// MetricsToken is JIDOKA_METRICS_TOKEN. When set, a scrape must send it
	// as a bearer token.
	MetricsToken string `yaml:"-"`
}

func checkTelemetry(telemetry Telemetry, serverListen string, getenv func(string) string) (Telemetry, error) {
	telemetry.OTLPEndpoint = strings.TrimSpace(telemetry.OTLPEndpoint)
	if telemetry.OTLPEndpoint != "" {
		parsed, err := url.Parse(telemetry.OTLPEndpoint)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return Telemetry{}, errors.New("telemetry.otlp_endpoint must be an http or https URL, such as http://localhost:4318")
		}
	}
	telemetry.MetricsListen = strings.TrimSpace(telemetry.MetricsListen)
	telemetry.MetricsToken = ""
	if telemetry.MetricsListen == "" {
		return telemetry, nil
	}
	if _, port, err := net.SplitHostPort(telemetry.MetricsListen); err != nil || port == "" {
		return Telemetry{}, fmt.Errorf("telemetry.metrics_listen must be a host and port, such as 127.0.0.1:9464")
	}
	if telemetry.MetricsListen == serverListen {
		return Telemetry{}, errors.New("telemetry.metrics_listen must differ from server.listen: metrics get a listener of their own")
	}
	if getenv != nil {
		telemetry.MetricsToken = strings.TrimSpace(getenv(MetricsTokenEnv))
	}
	return telemetry, nil
}
