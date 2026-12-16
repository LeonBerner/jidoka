package egress

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

const (
	// sharedTunnelLifetime bounds a tunnel through a shared proxy, which does
	// not know when a run ends.
	sharedTunnelLifetime = 40 * time.Minute
	// authorityPath is where a shared proxy shows its certificate.
	authorityPath = "/authority.pem"
	maxAuthority  = 64 << 10
)

// NewShared makes a proxy for every run of a cluster at once. It asks for no
// password, so whoever can reach it can use its credentials: the network must
// let only runs reach it. It sends HTTPS to the allowed hosts and the
// credentials' hosts, where they are public.
func NewShared(allowed []string, credentials []Credential, log io.Writer) (*Proxy, error) {
	// An empty list would allow every host.
	proxy, err := New(Options{Log: log, PublicOnly: true, Allowed: append([]string{""}, allowed...)})
	if err != nil {
		return nil, err
	}
	proxy.shared = proxy.Open(credentials)
	return proxy, nil
}

// SharedPlaceholder stands in for the credential name of a shared proxy. The
// proxy and the runs work it out apart from each other, so it is the same for
// every run. It is no secret: only a run can reach the proxy that fills it in.
func SharedPlaceholder(name string) string {
	sum := sha256.Sum256([]byte(name))
	return "jidoka-placeholder-" + hex.EncodeToString(sum[:16])
}

// SharedAccess asks the shared proxy at address, an http:// URL, for the
// certificate its runs trust.
func SharedAccess(ctx context.Context, address string) (Access, error) {
	ctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address+authorityPath, nil)
	if err != nil {
		return Access{}, err
	}
	response, err := (&http.Client{Transport: &http.Transport{DisableKeepAlives: true}}).Do(request)
	if err != nil {
		return Access{}, fmt.Errorf("ask the egress proxy for its certificate: %w", err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, maxAuthority))
	if err != nil {
		return Access{}, fmt.Errorf("ask the egress proxy for its certificate: %w", err)
	}
	if response.StatusCode != http.StatusOK || !x509.NewCertPool().AppendCertsFromPEM(body) {
		return Access{}, errors.New("the egress proxy gave no certificate; run jidoka kubernetes install again")
	}
	return Access{Proxy: address, Authority: string(body)}, nil
}

// admitShared finds the run of a request to a shared proxy, or answers the
// request and returns nil.
func (p *Proxy) admitShared(w http.ResponseWriter, r *http.Request) *Run {
	if r.Method == http.MethodGet && r.URL.Host == "" && r.URL.Path == authorityPath {
		_, _ = w.Write(p.authority.pem())
		return nil
	}
	if _, port := hostPort(r.Host, ""); r.Method != http.MethodConnect || port != "443" {
		http.Error(w, "CONNECT to approved HTTPS destinations only", http.StatusForbidden)
		return nil
	}
	return p.shared
}

// tunnelContext ends a tunnel with its run, or after a while when the proxy
// cannot know that the run ended.
func (p *Proxy) tunnelContext(run *Run) (context.Context, context.CancelFunc) {
	if p.shared == nil {
		return run.ctx, func() {}
	}
	return context.WithTimeout(run.ctx, sharedTunnelLifetime)
}
