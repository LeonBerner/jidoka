package egress

import (
	"crypto/tls"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Access holds no credential, only the run's own password for the proxy.
type Access struct {
	Proxy     string `json:"proxy"`
	Authority string `json:"authority"`
	Direct    string `json:"direct,omitempty"`
	PlainHTTP bool   `json:"plain_http,omitempty"`
	EveryTool bool   `json:"every_tool,omitempty"`
}

var systemRoots = []string{
	"/etc/ssl/certs/ca-certificates.crt",
	"/etc/pki/ca-trust/extracted/pem/tls-ca-bundle.pem",
	"/etc/pki/tls/certs/ca-bundle.crt",
	"/etc/ssl/ca-bundle.pem",
	"/etc/pki/tls/cacert.pem",
	"/etc/ssl/cert.pem",
}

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
	if a.PlainHTTP || a.EveryTool {
		proxied = append(proxied, "HTTP_PROXY", "http_proxy")
	}
	for _, name := range proxied {
		environment = append(environment, name+"="+a.Proxy)
	}
	if a.EveryTool {
		environment = append(environment, "NODE_USE_ENV_PROXY=1")
	}
	return append(environment,
		"NO_PROXY="+a.Direct, "no_proxy="+a.Direct,
		"SSL_CERT_FILE="+all, "GIT_SSL_CAINFO="+all, "REQUESTS_CA_BUNDLE="+all,
		"NODE_EXTRA_CA_CERTS="+own,
	), nil
}

// Go does not send loopback through a proxy, and on macOS before Go 1.27 it
// ignores SSL_CERT_FILE.
func StepTransport() (*http.Transport, error) {
	roots, err := trustedRoots()
	if err != nil {
		return nil, err
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
	transport.Proxy = func(request *http.Request) (*url.URL, error) {
		address, direct := os.Getenv(strings.ToUpper(request.URL.Scheme)+"_PROXY"), os.Getenv("NO_PROXY")
		host := strings.ToLower(request.URL.Hostname())
		ip, shown := shownAddress(host)
		here := shown && onLoopback(ip)
		if here && goesDirect(direct, host) {
			return nil, nil
		}
		if address != "" && (here || direct == "") {
			return url.Parse(address)
		}
		return http.ProxyFromEnvironment(request)
	}
	return transport, nil
}

func goesDirect(direct, host string) bool {
	return slices.ContainsFunc(strings.Split(direct, ","), func(entry string) bool {
		return entry != "" && (entry == host || strings.HasSuffix(host, "."+strings.TrimPrefix(entry, ".")))
	})
}
