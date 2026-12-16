package egress

import (
	"crypto/tls"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// Access is what a run's steps need to use the proxy. It holds no credential,
// only the run's own password for the proxy.
type Access struct {
	// Proxy is the proxy's URL, with the run's password.
	Proxy string `json:"proxy"`
	// Authority is the certificate, in PEM, that the proxy signs with.
	Authority string `json:"authority"`
	// Direct lists the hosts a step reaches without the proxy, as NO_PROXY
	// does.
	Direct string `json:"direct,omitempty"`
	// PlainHTTP sends http:// requests through the proxy too.
	PlainHTTP bool `json:"plain_http,omitempty"`
}

// systemRoots are where Linux distributions and macOS keep their roots.
var systemRoots = []string{
	"/etc/ssl/certs/ca-certificates.crt",
	"/etc/pki/ca-trust/extracted/pem/tls-ca-bundle.pem",
	"/etc/pki/tls/certs/ca-bundle.crt",
	"/etc/ssl/ca-bundle.pem",
	"/etc/pki/tls/cacert.pem",
	"/etc/ssl/cert.pem",
}

// Environment writes the certificates a step trusts into directory and
// returns base with the variables that send the step's HTTPS through the
// proxy. A root that SSL_CERT_FILE or NODE_EXTRA_CA_CERTS in base names stays
// trusted.
func (a Access) Environment(base []string, directory string) ([]string, error) {
	named := map[string]string{}
	for _, entry := range base {
		name, value, _ := strings.Cut(entry, "=")
		named[name] = value
	}
	var roots []byte
	for _, path := range append([]string{named["SSL_CERT_FILE"]}, systemRoots...) {
		if path == "" {
			continue
		}
		body, err := os.ReadFile(path)
		if err == nil {
			roots = body
			break
		}
		if path == named["SSL_CERT_FILE"] {
			return nil, fmt.Errorf("SSL_CERT_FILE: %w", err)
		}
	}
	if roots == nil {
		return nil, fmt.Errorf("no system certificates found; install ca-certificates, or set SSL_CERT_FILE")
	}
	extra := []byte(a.Authority)
	if path := named["NODE_EXTRA_CA_CERTS"]; path != "" {
		body, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("NODE_EXTRA_CA_CERTS: %w", err)
		}
		extra = append(append(body, '\n'), extra...)
	}
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return nil, err
	}
	all, own := filepath.Join(directory, "roots.pem"), filepath.Join(directory, "extra.pem")
	if err := os.WriteFile(all, append(append(roots, '\n'), extra...), 0o600); err != nil {
		return nil, err
	}
	if err := os.WriteFile(own, extra, 0o600); err != nil {
		return nil, err
	}
	environment := append([]string(nil), base...)
	proxied := []string{"HTTPS_PROXY", "https_proxy"}
	if a.PlainHTTP {
		proxied = append(proxied, "HTTP_PROXY", "http_proxy")
	}
	for _, name := range proxied {
		environment = append(environment, name+"="+a.Proxy)
	}
	return append(environment,
		"NO_PROXY="+a.Direct, "no_proxy="+a.Direct,
		"SSL_CERT_FILE="+all, "GIT_SSL_CAINFO="+all, "REQUESTS_CA_BUNDLE="+all,
		"NODE_EXTRA_CA_CERTS="+own,
	), nil
}

// StepTransport sends the HTTP of jidoka's own commands inside a step. It
// uses the step's proxy for every host, loopback included, and trusts
// SSL_CERT_FILE on macOS too. Go does neither by itself.
func StepTransport() (*http.Transport, error) {
	roots, err := trustedRoots()
	if err != nil {
		return nil, err
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
	transport.Proxy = func(request *http.Request) (*url.URL, error) {
		if address := os.Getenv(strings.ToUpper(request.URL.Scheme) + "_PROXY"); address != "" && os.Getenv("NO_PROXY") == "" {
			return url.Parse(address)
		}
		return http.ProxyFromEnvironment(request)
	}
	return transport, nil
}
