package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
)

const MetricsTokenEnv = "JIDOKA_METRICS_TOKEN"

type Telemetry struct {
	OTLPEndpoint  string `yaml:"otlp_endpoint"`
	MetricsListen string `yaml:"metrics_listen"`
	MetricsToken  string `yaml:"-"`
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
