package egress

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/iotest"
	"time"
)

const realKey = "sk-real-0123456789"

type world struct {
	proxy   *Proxy
	address string
	log     *lockedBuffer
	seen    chan *http.Request
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func newWorld(t *testing.T, options Options, answer http.HandlerFunc) world {
	t.Helper()
	made := world{log: &lockedBuffer{}, seen: make(chan *http.Request, 16)}
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		made.seen <- r
		if answer != nil {
			answer(w, r)
		}
	}))
	server.EnableHTTP2 = true
	server.StartTLS()
	t.Cleanup(server.Close)
	options.Log = made.log
	proxy, err := New(options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(proxy.Close)
	// The runner's own proxy stands in for DNS: it sends every name to the
	// server.
	names := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		upstream, err := net.Dial("tcp", server.Listener.Addr().String())
		if err != nil {
			t.Error(err)
			return
		}
		splice(context.Background(), w, upstream)
	}))
	t.Cleanup(names.Close)
	through, _ := url.Parse(names.URL)
	proxy.through = http.ProxyURL(through)
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	// The test server's certificate is for example.com.
	proxy.upstream.TLSClientConfig = &tls.Config{RootCAs: roots, ServerName: "example.com"}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	proxy.Serve(listener)
	made.proxy, made.address = proxy, listener.Addr().String()
	return made
}

func (w world) client(run *Run) *http.Client {
	return clientOf(run.Access(w.address))
}

func clientOf(access Access) *http.Client {
	proxy, _ := url.Parse(access.Proxy)
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM([]byte(access.Authority))
	return &http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(proxy), TLSClientConfig: &tls.Config{RootCAs: roots}, ForceAttemptHTTP2: true}}
}

func fixed(value string) func() (string, error) { return func() (string, error) { return value, nil } }

func key(hosts ...string) Credential {
	return Credential{Name: "API_KEY", Placeholder: NewPlaceholder(), Hosts: hosts, Value: fixed(realKey)}
}

func get(t *testing.T, client *http.Client, address string, prepare func(*http.Request)) (int, string) {
	t.Helper()
	request, err := http.NewRequest(http.MethodGet, address, nil)
	if err != nil {
		t.Fatal(err)
	}
	if prepare != nil {
		prepare(request)
	}
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return response.StatusCode, string(body)
}

func TestABoundHostGetsTheValueWhereverAKeyGoes(t *testing.T) {
	credential := key("api.example.test")
	w := newWorld(t, Options{}, nil)
	client := w.client(w.proxy.Open([]Credential{credential}))
	for name, each := range map[string]struct {
		query   string
		prepare func(*http.Request)
		got     func(*http.Request) string
		want    string
	}{
		"bearer": {prepare: func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+credential.Placeholder) },
			got: func(r *http.Request) string { return r.Header.Get("Authorization") }, want: "Bearer " + realKey},
		"x-api-key": {prepare: func(r *http.Request) { r.Header.Set("X-Api-Key", credential.Placeholder) },
			got: func(r *http.Request) string { return r.Header.Get("X-Api-Key") }, want: realKey},
		"basic": {prepare: func(r *http.Request) { r.SetBasicAuth("x-access-token", credential.Placeholder) },
			got: func(r *http.Request) string { _, password, _ := r.BasicAuth(); return password }, want: realKey},
		"query": {query: "?alt=sse&key=" + credential.Placeholder,
			got: func(r *http.Request) string { return r.URL.RawQuery }, want: "alt=sse&key=" + realKey},
	} {
		if status, body := get(t, client, "https://api.example.test/v1/messages"+each.query, each.prepare); status != http.StatusOK {
			t.Fatalf("%s: %d %s", name, status, body)
		}
		request := <-w.seen
		if got := each.got(request); got != each.want {
			t.Errorf("%s: the host got %q, want %q", name, got, each.want)
		}
		if request.Host != "api.example.test" || request.Header.Get("Proxy-Authorization") != "" || request.Header.Get("X-Forwarded-For") != "" {
			t.Errorf("%s: the host got Host %q and headers %v", name, request.Host, request.Header)
		}
	}
}

func TestTheValueGoesNowhereAHostCouldPublishIt(t *testing.T) {
	credential := key("api.example.test")
	body := make(chan string, 1)
	w := newWorld(t, Options{}, func(_ http.ResponseWriter, r *http.Request) {
		read, _ := io.ReadAll(r.Body)
		body <- string(read)
	})
	client := w.client(w.proxy.Open([]Credential{credential}))
	address := "https://api.example.test/" + credential.Placeholder + "?body=" + credential.Placeholder
	request, _ := http.NewRequest(http.MethodPost, address, strings.NewReader(credential.Placeholder))
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	want := "/" + credential.Placeholder + "?body=" + credential.Placeholder + " " + credential.Placeholder
	if got := (<-w.seen).URL.String() + " " + <-body; got != want {
		t.Fatalf("the host got %s, want %s", got, want)
	}
}

func TestAPlaceholderToAnotherHostIsRefusedAndLogged(t *testing.T) {
	model, forge := key("api.example.test"), key("forge.example.test")
	w := newWorld(t, Options{}, nil)
	client := w.client(w.proxy.Open([]Credential{model, forge}))
	other := NewPlaceholder()
	for name, prepare := range map[string]func(*http.Request){
		"a header":          func(r *http.Request) { r.Header.Set("X-Note", "look: "+model.Placeholder) },
		"a Basic pair":      func(r *http.Request) { r.SetBasicAuth("x", model.Placeholder) },
		"the path":          func(r *http.Request) { r.URL.Path = "/" + model.Placeholder },
		"a key parameter":   func(r *http.Request) { r.URL.RawQuery = "key=" + model.Placeholder },
		"another run's own": func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+other) },
	} {
		if status, body := get(t, client, "https://forge.example.test/", prepare); status != http.StatusForbidden {
			t.Errorf("%s: got %d %s, want 403", name, status, body)
		}
	}
	if len(w.seen) != 0 {
		t.Fatal("the host was asked")
	}
	if log := w.log.String(); !strings.Contains(log, "forge.example.test:443") || strings.Contains(log, realKey) {
		t.Fatalf("log = %q", log)
	}
}

func TestARequestCannotNameAnotherHostInItsHostHeader(t *testing.T) {
	credential := key("api.example.test")
	w := newWorld(t, Options{}, nil)
	client := w.client(w.proxy.Open([]Credential{credential}))
	status, _ := get(t, client, "https://api.example.test/", func(r *http.Request) {
		r.Host = "attacker.example.test"
		r.Header.Set("X-Api-Key", credential.Placeholder)
	})
	if status != http.StatusForbidden || len(w.seen) != 0 {
		t.Fatalf("got %d, and the host was asked %d times", status, len(w.seen))
	}
}

func TestAHostWithNoCredentialIsTunnelledUnread(t *testing.T) {
	credential := key("api.example.test")
	w := newWorld(t, Options{}, nil)
	client := w.client(w.proxy.Open([]Credential{credential}))
	if _, err := client.Get("https://example.com/"); err == nil || !strings.Contains(err.Error(), "certificate") {
		t.Fatalf("the proxy's authority signed for a host it must not read: %v", err)
	}
	client.Transport.(*http.Transport).TLSClientConfig = w.proxy.upstream.TLSClientConfig
	if status, _ := get(t, client, "https://example.com/", func(r *http.Request) { r.Header.Set("X-Note", credential.Placeholder) }); status != http.StatusOK {
		t.Fatalf("status = %d", status)
	}
	if got := (<-w.seen).Header.Get("X-Note"); got != credential.Placeholder {
		t.Fatalf("the host got %q", got)
	}
}

func TestAnAnswerThatEchoesTheValueShowsThePlaceholder(t *testing.T) {
	credential := key("api.example.test")
	w := newWorld(t, Options{}, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Accept-Encoding") != "" {
			t.Errorf("the host may compress its answer: %q", r.Header.Get("Accept-Encoding"))
		}
		w.Header().Set("X-Echo", r.Header.Get("X-Api-Key"))
		fmt.Fprintf(w, "your key is %s.", r.Header.Get("X-Api-Key"))
	})
	client := w.client(w.proxy.Open([]Credential{credential}))
	request, _ := http.NewRequest(http.MethodGet, "https://api.example.test/", nil)
	request.Header.Set("X-Api-Key", credential.Placeholder)
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(response.Body)
	if string(body) != "your key is "+credential.Placeholder+"." || response.Header.Get("X-Echo") != credential.Placeholder {
		t.Fatalf("body %q, header %q", body, response.Header.Get("X-Echo"))
	}
}

func TestAStreamPassesAsItArrives(t *testing.T) {
	credential := key("api.example.test")
	next := make(chan struct{})
	w := newWorld(t, Options{}, func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, "data: one\n\n")
		w.(http.Flusher).Flush()
		<-next
		fmt.Fprint(w, "data: two\n\n")
	})
	response, err := w.client(w.proxy.Open([]Credential{credential})).Get("https://api.example.test/")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	reader := bufio.NewReader(response.Body)
	if line, err := reader.ReadString('\n'); err != nil || line != "data: one\n" {
		t.Fatalf("%q, %v", line, err)
	}
	close(next)
	if rest, _ := io.ReadAll(reader); string(rest) != "\ndata: two\n\n" {
		t.Fatalf("rest = %q", rest)
	}
}

func TestAWebSocketGetsTheValueAndThenPasses(t *testing.T) {
	credential := key("api.example.test")
	w := newWorld(t, Options{}, func(w http.ResponseWriter, _ *http.Request) {
		conn, buffered, err := http.NewResponseController(w).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		fmt.Fprint(conn, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n")
		line, _ := buffered.ReadString('\n')
		fmt.Fprint(conn, "echo "+line)
	})
	client := w.client(w.proxy.Open([]Credential{credential}))
	client.Transport.(*http.Transport).ForceAttemptHTTP2 = false
	// A client with a timeout gives a body that cannot be written to.
	client.Timeout = 0
	request, _ := http.NewRequest(http.MethodGet, "https://api.example.test/v1/responses", nil)
	request.Header = http.Header{"Upgrade": {"websocket"}, "Connection": {"Upgrade"}, "Authorization": {"Bearer " + credential.Placeholder}}
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("status = %d", response.StatusCode)
	}
	fmt.Fprint(response.Body.(io.Writer), "hello\n")
	if line, _ := bufio.NewReader(response.Body).ReadString('\n'); line != "echo hello\n" {
		t.Fatalf("got %q", line)
	}
	if got := (<-w.seen).Header.Get("Authorization"); got != "Bearer "+realKey {
		t.Fatalf("the host got %q", got)
	}
}

func TestAChangedValueAppliesToTheNextRequest(t *testing.T) {
	value := "first"
	credential := Credential{Name: "API_KEY", Placeholder: NewPlaceholder(), Hosts: []string{"api.example.test"}, Value: func() (string, error) {
		if value == "" {
			return "", errors.New("the file is gone")
		}
		return value, nil
	}}
	w := newWorld(t, Options{}, nil)
	client := w.client(w.proxy.Open([]Credential{credential}))
	for _, value = range []string{"first", "second"} {
		get(t, client, "https://api.example.test/", func(r *http.Request) { r.Header.Set("X-Api-Key", credential.Placeholder) })
		if got := (<-w.seen).Header.Get("X-Api-Key"); got != value {
			t.Fatalf("the host got %q, want %q", got, value)
		}
	}
	value = ""
	if status, _ := get(t, client, "https://api.example.test/", nil); status != http.StatusBadGateway || len(w.seen) != 0 {
		t.Fatalf("a value that cannot be read: status %d, %d requests", status, len(w.seen))
	}
}

func TestOnlyAnOpenRunUsesTheProxy(t *testing.T) {
	credential := key("api.example.test")
	w := newWorld(t, Options{}, nil)
	run := w.proxy.Open([]Credential{credential})
	client := w.client(run)
	if status, _ := get(t, client, "https://api.example.test/", nil); status != http.StatusOK {
		t.Fatalf("status = %d", status)
	}
	<-w.seen
	run.Close()
	// Close ends the run's connections as it returns, but a kept-alive tunnel
	// may still carry one request before it is torn down. The proxy refuses
	// that one itself, so either way the host never hears from a closed run.
	if response, err := client.Get("https://api.example.test/"); err == nil {
		response.Body.Close()
		if response.StatusCode != http.StatusForbidden {
			t.Fatalf("a closed run got %d", response.StatusCode)
		}
	}
	if len(w.seen) != 0 {
		t.Fatalf("the host was asked %d times after the run closed", len(w.seen))
	}
	stranger := w.client(w.proxy.Open(nil))
	stranger.Transport.(*http.Transport).Proxy = http.ProxyURL(&url.URL{Scheme: "http", Host: w.address})
	if _, err := stranger.Get("https://api.example.test/"); err == nil || !strings.Contains(err.Error(), "Proxy Authentication Required") {
		t.Fatalf("err = %v", err)
	}
}

func TestAContainersProxyReachesOnlyPublicAndNamedHosts(t *testing.T) {
	w := newWorld(t, Options{PublicOnly: true}, nil)
	w.proxy.through = func(*http.Request) (*url.URL, error) { return nil, nil }
	client := w.client(w.proxy.Open(nil))
	for _, address := range []string{"https://127.0.0.1:1/", "https://169.254.169.254/", "https://localhost/"} {
		if _, err := client.Get(address); err == nil || !strings.Contains(err.Error(), "Forbidden") {
			t.Errorf("%s: %v", address, err)
		}
	}
	w = newWorld(t, Options{PublicOnly: true, Allowed: []string{"named.example.test", "*.below.example.test"}}, nil)
	for host, want := range map[string]bool{"named.example.test": true, "a.below.example.test": true, "below.example.test": false, "other.example.test": false} {
		if _, err := w.proxy.permit(host); (err == nil) != want {
			t.Errorf("%s: %v", host, err)
		}
	}
}

func TestPlainHTTPGetsTheValueOnlyAtABoundPort(t *testing.T) {
	seen := make(chan string, 2)
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { seen <- r.Header.Get("Authorization") }))
	defer server.Close()
	credential := key("http://" + server.Listener.Addr().String())
	w := newWorld(t, Options{}, nil)
	w.proxy.through = func(*http.Request) (*url.URL, error) { return nil, nil }
	client := w.client(w.proxy.Open([]Credential{credential}))
	authorize := func(r *http.Request) { r.Header.Set("Authorization", "token "+credential.Placeholder) }
	if status, body := get(t, client, server.URL, authorize); status != http.StatusOK || <-seen != "token "+realKey {
		t.Fatalf("%d %s", status, body)
	}
	if status, _ := get(t, client, "http://127.0.0.1:1/", authorize); status != http.StatusForbidden {
		t.Fatalf("status = %d", status)
	}
}

func TestPlainHTTPGetsNoValueThatIsBoundToHTTPS(t *testing.T) {
	seen := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { seen <- r.Header.Get("Authorization") }))
	defer server.Close()
	credential := key(server.Listener.Addr().String())
	w := newWorld(t, Options{}, nil)
	w.proxy.through = func(*http.Request) (*url.URL, error) { return nil, nil }
	client := w.client(w.proxy.Open([]Credential{credential}))
	authorize := func(r *http.Request) { r.Header.Set("Authorization", "token "+credential.Placeholder) }
	if status, _ := get(t, client, server.URL, authorize); status != http.StatusForbidden {
		t.Fatalf("status = %d", status)
	}
	select {
	case got := <-seen:
		t.Fatalf("the host got %q over plain HTTP", got)
	default:
	}
}

func TestHiderFindsAValueHoweverItArrives(t *testing.T) {
	secrets := []secret{{placeholder: "<one>", value: "abXab"}, {placeholder: "<two>", value: "secret"}}
	text := "abXab abXabXab secre secret ab abX"
	want := "<one> <one>Xab secre <two> ab abX"
	for name, source := range map[string]io.Reader{"whole": strings.NewReader(text), "by the byte": iotest.OneByteReader(strings.NewReader(text)), "by halves": iotest.HalfReader(strings.NewReader(text))} {
		got, err := io.ReadAll(newHider(io.NopCloser(source), secrets))
		if err != nil || string(got) != want {
			t.Errorf("%s: %q, %v; want %q", name, got, err, want)
		}
	}
}

func TestEnvironmentKeepsTheRootsAStepTrusted(t *testing.T) {
	directory := t.TempDir()
	corporate, node := filepath.Join(directory, "corporate.pem"), filepath.Join(directory, "node.pem")
	for path, body := range map[string]string{corporate: "corporate", node: "node"} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	access := Access{Proxy: "http://run:x@127.0.0.1:1", Authority: "authority", Direct: "localhost"}
	environment, err := access.Environment([]string{"SSL_CERT_FILE=" + corporate, "NODE_EXTRA_CA_CERTS=" + node, "HTTPS_PROXY=http://old"}, filepath.Join(directory, "run"))
	if err != nil {
		t.Fatal(err)
	}
	values := map[string]string{}
	for _, entry := range environment {
		name, value, _ := strings.Cut(entry, "=")
		values[name] = value
	}
	if values["HTTPS_PROXY"] != access.Proxy || values["NO_PROXY"] != "localhost" || values["HTTP_PROXY"] != "" {
		t.Fatalf("environment = %v", environment)
	}
	for name, want := range map[string]string{"SSL_CERT_FILE": "corporate\nnode\nauthority", "GIT_SSL_CAINFO": "corporate\nnode\nauthority", "NODE_EXTRA_CA_CERTS": "node\nauthority"} {
		if body, err := os.ReadFile(values[name]); err != nil || string(body) != want {
			t.Errorf("%s holds %q, %v; want %q", name, body, err, want)
		}
	}
	if _, err := access.Environment([]string{"SSL_CERT_FILE=" + directory + "/missing"}, directory); err == nil {
		t.Fatal("a missing SSL_CERT_FILE passed")
	}
}

func TestProxyDeniesUnapprovedAndInternalDestinations(t *testing.T) {
	handler, err := NewShared([]string{"chatgpt.com"}, nil, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(handler.Close)
	password := randomHex()
	if _, err := handler.Register(Registration{Password: password, Seconds: 60}); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"169.254.169.254:443", "10.0.0.1:443", "evil.example:443", "chatgpt.com:80", "chatgpt.com.evil.test:443"} {
		request := httptest.NewRequest(http.MethodConnect, "http://"+target, nil)
		request.Host = target
		request.SetBasicAuth("run", password)
		request.Header.Set("Proxy-Authorization", request.Header.Get("Authorization"))
		answer := httptest.NewRecorder()
		handler.ServeHTTP(answer, request)
		if answer.Code != http.StatusForbidden {
			t.Fatalf("%s: %d", target, answer.Code)
		}
	}
	for _, ip := range []string{"127.0.0.1", "10.0.0.1", "169.254.169.254", "100.64.0.1", "::1", "fc00::1", "::ffff:192.168.1.1"} {
		if PublicAddress(netip.MustParseAddr(ip)) {
			t.Errorf("%s is public", ip)
		}
	}
	if !PublicAddress(netip.MustParseAddr("8.8.8.8")) {
		t.Error("8.8.8.8 is not public")
	}
}

func TestACertificateIsNotNamedLikeItsIssuer(t *testing.T) {
	signer, err := newAuthority()
	if err != nil {
		t.Fatal(err)
	}
	made, err := signer.leaf("api.example.com")
	if err != nil {
		t.Fatal(err)
	}
	if made.Leaf.Subject.String() == made.Leaf.Issuer.String() {
		t.Fatalf("subject and issuer are both %s", made.Leaf.Subject)
	}
}
