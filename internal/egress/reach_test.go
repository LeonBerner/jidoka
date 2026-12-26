package egress

import (
	"bufio"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
)

const (
	homeAddress  = "192.168.7.30"
	planeAddress = "192.168.7.9"
	ownAddress   = "192.168.7.20"
	webAddress   = "93.184.216.34"
	reachSetting = "sandbox.reach"
)

type network struct {
	proxy    *Proxy
	run      *Run
	address  string
	log      *lockedBuffer
	answers  map[string][][]string
	mu       sync.Mutex
	lookups  []string
	connects []string
}

func newNetwork(t *testing.T, options Options, answers map[string][][]string) *network {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if target := r.URL.Query().Get("to"); target != "" {
			http.Redirect(w, r, target, http.StatusFound)
			return
		}
		fmt.Fprint(w, "reached")
	}))
	t.Cleanup(server.Close)
	made := &network{log: &lockedBuffer{}, answers: answers}
	options.Log = made.log
	proxy, err := New(options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(proxy.Close)
	proxy.through = func(*http.Request) (*url.URL, error) { return nil, nil }
	proxy.own = func() ([]netip.Addr, error) { return []netip.Addr{netip.MustParseAddr(ownAddress)}, nil }
	proxy.lookup = func(_ context.Context, _, host string) ([]netip.Addr, error) { return made.lookup(host) }
	proxy.connect = func(ctx context.Context, _, address string) (net.Conn, error) {
		made.mu.Lock()
		made.connects = append(made.connects, unmapped(address))
		made.mu.Unlock()
		return (&net.Dialer{}).DialContext(ctx, "tcp", server.Listener.Addr().String())
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	proxy.Serve(listener)
	made.proxy, made.run, made.address = proxy, proxy.Open(nil), listener.Addr().String()
	return made
}

func (n *network) lookup(host string) ([]netip.Addr, error) {
	if literal, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{literal}, nil
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	n.lookups = append(n.lookups, host)
	rounds := n.answers[host]
	if len(rounds) == 0 {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	if len(rounds) > 1 {
		n.answers[host] = rounds[1:]
	}
	var ips []netip.Addr
	for _, text := range rounds[0] {
		ips = append(ips, netip.MustParseAddr(text))
	}
	return ips, nil
}

func (n *network) reached() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	reached := n.connects
	n.connects = nil
	return reached
}

func unmapped(address string) string {
	parsed, err := netip.ParseAddrPort(address)
	if err != nil {
		return address
	}
	return netip.AddrPortFrom(parsed.Addr().Unmap(), parsed.Port()).String()
}

func always(addresses ...string) [][]string { return [][]string{addresses} }

var methods = []string{"plain", "CONNECT"}

func (n *network) ask(t *testing.T, method, target string) (status int, shown string) {
	t.Helper()
	if method == "plain" {
		return get(t, clientOf(n.run.Access(n.address)), "http://"+target+"/", nil)
	}
	// Tools drop the body of a refused CONNECT, and many show its status line.
	status, shown, _ = n.tunnel(t, target)
	return status, shown
}

func (n *network) tunnel(t *testing.T, target string) (status int, line, body string) {
	t.Helper()
	conn, err := net.Dial("tcp", n.address)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	request := &http.Request{Method: http.MethodConnect, URL: &url.URL{Opaque: target}, Host: target, Header: http.Header{}}
	request.SetBasicAuth("run", n.run.password)
	request.Header.Set("Proxy-Authorization", request.Header.Get("Authorization"))
	request.Header.Del("Authorization")
	if err := request.Write(conn); err != nil {
		t.Fatal(err)
	}
	response, err := http.ReadResponse(bufio.NewReader(conn), request)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode == http.StatusOK {
		return response.StatusCode, response.Status, ""
	}
	read, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return response.StatusCode, response.Status, string(read)
}

func (n *network) mustOpen(t *testing.T, target, connected string) {
	t.Helper()
	for _, method := range methods {
		status, shown := n.ask(t, method, target)
		if got := n.reached(); status != http.StatusOK || !slices.Equal(got, []string{connected}) {
			t.Errorf("%s %s: %d %q, connected to %q, want %q", method, target, status, shown, got, connected)
		}
	}
}

func (n *network) mustRefuse(t *testing.T, target string) {
	t.Helper()
	for _, method := range methods {
		status, shown := n.ask(t, method, target)
		if got := n.reached(); status != http.StatusForbidden || len(got) != 0 {
			t.Errorf("%s %s: %d %q, connected to %q, want 403 and no connection", method, target, status, shown, got)
		}
	}
}

func TestAnAddressThatIsNotPublicIsRefusedInEachForm(t *testing.T) {
	n := newNetwork(t, Options{PublicOnly: true, ReachSetting: reachSetting}, map[string][][]string{
		"localhost":                       always("::1", "127.0.0.1"),
		"2130706433":                      always("127.0.0.1"),
		"0x7f000001":                      always("127.0.0.1"),
		"127.1":                           always("127.0.0.1"),
		"loopback.example.test":           always("127.0.0.1"),
		"127.0.0.1.names.example.test":    always("127.0.0.1"),
		"10.0.0.1.names.example.test":     always("10.0.0.1"),
		"mapped.example.test":             always("::ffff:10.0.0.1"),
		"metadata.example.test":           always("169.254.169.254"),
		"public-first.example.test":       always(webAddress, "10.0.0.1"),
		"private-first.example.test":      always("10.0.0.1", webAddress),
		"public-over-ipv4.example.test":   always("::1", webAddress),
		"machine-on-the-lan.example.test": always(homeAddress),
	})
	for _, target := range []string{
		"127.0.0.1:4711", "localhost:4711", "[::1]:4711", "[::ffff:127.0.0.1]:4711", "2130706433:4711", "0x7f000001:4711", "127.1:4711",
		"0.0.0.0:4711", "[::]:4711", ownAddress + ":4711", homeAddress + ":4711", "10.0.0.1:80", "172.16.0.1:80", "100.64.0.1:80",
		"169.254.169.254:80", "[::ffff:169.254.169.254]:80", "[fe80::1]:80", "[fd00:ec2::254]:80",
		"loopback.example.test:4711", "loopback.example.test:443", "127.0.0.1.names.example.test:4711", "10.0.0.1.names.example.test:80",
		"mapped.example.test:80", "metadata.example.test:80", "machine-on-the-lan.example.test:443",
		"public-first.example.test:443", "private-first.example.test:443", "public-over-ipv4.example.test:443",
	} {
		n.mustRefuse(t, target)
	}
}

func TestAnIPv6AddressThatHoldsAPrivateIPv4AddressIsNotPublic(t *testing.T) {
	for _, ip := range []string{
		"::ffff:10.0.0.1", "::127.0.0.1", "64:ff9b::127.0.0.1", "64:ff9b::10.0.0.1", "64:ff9b::169.254.169.254", "64:ff9b:1::10.0.0.1",
		"2002:7f00:1::1", "2002:a00:1::1", "fec0::1",
	} {
		if PublicAddress(netip.MustParseAddr(ip)) {
			t.Errorf("%s is public", ip)
		}
	}
	// On a network with only IPv6, each IPv4 host has an address like this one.
	for _, ip := range []string{"64:ff9b::8.8.8.8", "2606:4700::1111"} {
		if !PublicAddress(netip.MustParseAddr(ip)) {
			t.Errorf("%s is not public", ip)
		}
	}
}

func TestTheProxyConnectsToTheAddressThatItChecked(t *testing.T) {
	for _, method := range methods {
		n := newNetwork(t, Options{PublicOnly: true, ReachSetting: reachSetting}, map[string][][]string{"turns.example.test": {{webAddress}, {"127.0.0.1"}}})
		if status, shown := n.ask(t, method, "turns.example.test:80"); status != http.StatusOK {
			t.Errorf("%s: %d %q", method, status, shown)
		}
		if got := n.reached(); !slices.Equal(got, []string{webAddress + ":80"}) || len(n.lookups) != 1 {
			t.Errorf("%s: connected to %q after the lookups %q", method, got, n.lookups)
		}
		if status, shown := n.ask(t, method, "turns.example.test:80"); status != http.StatusForbidden || len(n.reached()) != 0 {
			t.Errorf("%s, once the name is private: %d %q", method, status, shown)
		}
	}
}

func TestARefusalNamesTheHostThePortAndTheSetting(t *testing.T) {
	for host, port := range map[string]string{"nas.home": "5001", "192.168.7.31": "8080", "::1": "4711"} {
		target := net.JoinHostPort(host, port)
		for _, method := range methods {
			n := newNetwork(t, Options{PublicOnly: true, ReachSetting: reachSetting}, map[string][][]string{"nas.home": always(homeAddress)})
			status, shown := n.ask(t, method, target)
			if status != http.StatusForbidden {
				t.Errorf("%s %s: %d", method, target, status)
			}
			for where, text := range map[string]string{"the step": shown, "the runner's log": n.log.String()} {
				if !strings.Contains(text, host) || !strings.Contains(text, port) || !strings.Contains(text, reachSetting) {
					t.Errorf("%s %s: %s gets %q, want the host, the port and %s", method, target, where, strings.TrimSpace(text), reachSetting)
				}
			}
		}
	}
}

func TestARefusalNamesNoSettingThatTheRunnerDoesNotHave(t *testing.T) {
	n := newNetwork(t, Options{PublicOnly: true}, nil)
	for _, method := range methods {
		if status, shown := n.ask(t, method, "10.0.0.1:80"); status != http.StatusForbidden || strings.Contains(shown, reachSetting) {
			t.Errorf("%s: %d %q", method, status, shown)
		}
	}
}

func TestReachOpensOneHostAtOnePort(t *testing.T) {
	n := newNetwork(t, Options{
		PublicOnly: true, ReachSetting: reachSetting,
		Reach: []string{"forge.home:3000", "localhost:11434", ownAddress + ":9000", "[fd12::7]:8080"},
	}, map[string][][]string{
		"forge.home":       always(homeAddress),
		"other.home":       always(homeAddress),
		"sub.forge.home":   always(homeAddress),
		"localhost":        always("127.0.0.1"),
		"web.example.test": always(webAddress),
	})
	for target, connected := range map[string]string{
		"forge.home:3000":     homeAddress + ":3000",
		"FORGE.home:3000":     homeAddress + ":3000",
		"localhost:11434":     "127.0.0.1:11434",
		ownAddress + ":9000":  ownAddress + ":9000",
		"[fd12::7]:8080":      "[fd12::7]:8080",
		"web.example.test:80": webAddress + ":80",
	} {
		n.mustOpen(t, target, connected)
	}
	for _, target := range []string{
		"forge.home:3001", "forge.home:80", "forge.home:443", "sub.forge.home:3000", "other.home:3000", homeAddress + ":3000",
		"localhost:11435", "127.0.0.1:11434", ownAddress + ":9001", "[fd12::7]:8081", "[fd12::8]:8080",
	} {
		n.mustRefuse(t, target)
	}
}

func TestReachNeverOpensTheControlPlane(t *testing.T) {
	const port = "4711"
	for controlPlane, addresses := range map[string][]string{
		"127.0.0.1:" + port:       {"127.0.0.1", "127.0.0.2", "::1", "0.0.0.0", "::", "::ffff:127.0.0.1", "64:ff9b::127.0.0.1", "2002:7f00:1::1", ownAddress},
		"localhost:" + port:       {"127.0.0.1", "::1", ownAddress},
		"tsune.home:" + port:      {planeAddress, "::ffff:" + planeAddress, "64:ff9b::" + planeAddress, "2002:c0a8:709::1"},
		planeAddress + ":" + port: {planeAddress, "64:ff9b::" + planeAddress, "2002:c0a8:709::1"},
	} {
		for _, address := range addresses {
			t.Run(controlPlane+" as "+address, func(t *testing.T) {
				n := newNetwork(t, Options{
					PublicOnly: true, ReachSetting: reachSetting, ControlPlane: controlPlane,
					Reach: []string{"nas.home:" + port, "nas.home:5001", "both.home:" + port, "moves.home:" + port},
				}, map[string][][]string{
					"localhost":  always("127.0.0.1"),
					"tsune.home": always(planeAddress),
					"nas.home":   always(address),
					"both.home":  always(homeAddress, address),
					"moves.home": {{homeAddress}, {homeAddress}, {address}},
				})
				n.mustOpen(t, "moves.home:"+port, homeAddress+":"+port)
				for _, host := range []string{"nas.home", "both.home", "moves.home"} {
					n.mustRefuse(t, host+":"+port)
					for _, method := range methods {
						if _, shown := n.ask(t, method, host+":"+port); !strings.Contains(shown, "control plane") || strings.Contains(shown, reachSetting) {
							t.Errorf("%s %s: the step gets %q, want the control plane named, and no setting", method, host, strings.TrimSpace(shown))
						}
					}
				}
				n.reached()
				n.mustOpen(t, "nas.home:5001", unmapped(net.JoinHostPort(address, "5001")))
			})
		}
	}
}

func TestNoAddressOfThisMachineOpensItsControlPlane(t *testing.T) {
	const publicAddress, otherAddress = "2606:4700::20", "2606:4700::21"
	for _, controlPlane := range []string{ownAddress + ":4711", "tsune.home:4711"} {
		t.Run(controlPlane, func(t *testing.T) {
			n := newNetwork(t, Options{PublicOnly: true, ReachSetting: reachSetting, ControlPlane: controlPlane}, map[string][][]string{
				"tsune.home":         always(ownAddress),
				"this.example.test":  always(publicAddress),
				"other.example.test": always(otherAddress),
			})
			n.proxy.own = func() ([]netip.Addr, error) {
				return []netip.Addr{netip.MustParseAddr(ownAddress), netip.MustParseAddr(publicAddress)}, nil
			}
			for _, target := range []string{"[" + publicAddress + "]:4711", "this.example.test:4711"} {
				n.mustRefuse(t, target)
				for _, method := range methods {
					if _, shown := n.ask(t, method, target); !strings.Contains(shown, "control plane") {
						t.Errorf("%s %s: the step gets %q, want the control plane named", method, target, strings.TrimSpace(shown))
					}
				}
			}
			n.reached()
			n.mustOpen(t, "this.example.test:443", "["+publicAddress+"]:443")
			n.mustOpen(t, "other.example.test:4711", "["+otherAddress+"]:4711")
		})
	}
}

func TestAControlPlaneOnAnotherMachineClosesNoPublicAddress(t *testing.T) {
	const publicAddress = "2606:4700::20"
	answers := map[string][][]string{"tsune.home": always(planeAddress), "this.example.test": always(publicAddress), "web.example.test": always(webAddress)}
	n := newNetwork(t, Options{PublicOnly: true, ReachSetting: reachSetting, ControlPlane: "tsune.home:443"}, answers)
	n.proxy.own = func() ([]netip.Addr, error) { return []netip.Addr{netip.MustParseAddr(publicAddress)}, nil }
	n.mustOpen(t, "this.example.test:443", "["+publicAddress+"]:443")
	n.mustOpen(t, "web.example.test:443", webAddress+":443")
	delete(answers, "tsune.home")
	n.mustOpen(t, "web.example.test:443", webAddress+":443")
}

func TestAStepLearnsWhyAHostDoesNotAnswer(t *testing.T) {
	refused := &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
	for name, test := range map[string]struct {
		looked, connected error
		cause             string
	}{
		"a wrong name":         {looked: &net.DNSError{Err: "no such host", Name: "web.example.test", IsNotFound: true}, cause: "no such host"},
		"no answer of the DNS": {looked: &net.DNSError{Err: "i/o timeout", Name: "web.example.test", IsTimeout: true}, cause: "timeout"},
		"a closed port":        {connected: refused, cause: "connection refused"},
	} {
		for runner, options := range map[string]Options{
			"local":  {PublicOnly: true, ReachSetting: reachSetting, Reach: []string{"web.example.test:3000"}},
			"docker": {PublicOnly: true},
		} {
			n := newNetwork(t, options, nil)
			n.proxy.lookup = func(context.Context, string, string) ([]netip.Addr, error) {
				return []netip.Addr{netip.MustParseAddr(webAddress)}, test.looked
			}
			n.proxy.connect = func(context.Context, string, string) (net.Conn, error) { return nil, test.connected }
			for _, port := range []string{"80", "3000"} {
				plain, page := n.ask(t, "plain", "web.example.test:"+port)
				tunnelled, _, body := n.tunnel(t, "web.example.test:"+port)
				if plain != http.StatusBadGateway || tunnelled != http.StatusBadGateway {
					t.Errorf("%s, %s at %s: %d and CONNECT %d, want 502", runner, name, port, plain, tunnelled)
				}
				for method, shown := range map[string]string{"plain": page, "CONNECT": body} {
					if strings.Contains(shown, test.cause) != (runner == "local") {
						t.Errorf("%s, %s at %s, %s: the step gets %q, and %q belongs only in the answer of a local runner", runner, name, port, method, strings.TrimSpace(shown), test.cause)
					}
				}
			}
		}
	}
}

func TestTheAddressesOfThisMachineHoldLoopback(t *testing.T) {
	own, err := ownAddresses()
	if err != nil || !slices.Contains(own, netip.MustParseAddr("127.0.0.1")) {
		t.Fatalf("%v, %v, want 127.0.0.1 among them", own, err)
	}
}

func TestARedirectOpensNothing(t *testing.T) {
	n := newNetwork(t, Options{PublicOnly: true, ReachSetting: reachSetting, Reach: []string{"forge.home:3000"}}, map[string][][]string{
		"forge.home":       always(homeAddress),
		"router.home":      always("192.168.7.1"),
		"web.example.test": always(webAddress),
	})
	client := clientOf(n.run.Access(n.address))
	for from, connected := range map[string]string{"web.example.test": webAddress + ":80", "forge.home:3000": homeAddress + ":3000"} {
		for _, to := range []string{"http://router.home/", "http://169.254.169.254/", "http://forge.home:3001/"} {
			status, shown := get(t, client, "http://"+from+"/?to="+url.QueryEscape(to), nil)
			if got := n.reached(); status != http.StatusForbidden || !slices.Equal(got, []string{connected}) {
				t.Errorf("%s to %s: %d %q, connected to %q", from, to, status, shown, got)
			}
		}
		if response, err := client.Get("http://" + from + "/?to=" + url.QueryEscape("https://router.home/")); err == nil {
			response.Body.Close()
			t.Errorf("%s to https://router.home/: %d", from, response.StatusCode)
		}
		if got := n.reached(); !slices.Equal(got, []string{connected}) {
			t.Errorf("%s to https://router.home/: connected to %q", from, got)
		}
	}
}

func TestTheHostOfACredentialIsOpenWithoutReach(t *testing.T) {
	w := newWorld(t, Options{PublicOnly: true, ReachSetting: reachSetting}, nil)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, r.Header.Get("X-Api-Key")) }))
	defer server.Close()
	secure := httptest.NewTLSServer(server.Config.Handler)
	defer secure.Close()
	w.proxy.upstream.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	w.proxy.through = func(*http.Request) (*url.URL, error) { return nil, nil }
	w.proxy.lookup = func(context.Context, string, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr(homeAddress)}, nil
	}
	w.proxy.connect = func(ctx context.Context, _, address string) (net.Conn, error) {
		to := server.Listener.Addr().String()
		if strings.HasSuffix(address, ":8443") {
			to = secure.Listener.Addr().String()
		}
		return (&net.Dialer{}).DialContext(ctx, "tcp", to)
	}
	credential := key("http://forge.home:3000", "model.home:8443")
	client := w.client(w.proxy.Open([]Credential{credential}))
	send := func(r *http.Request) { r.Header.Set("X-Api-Key", credential.Placeholder) }
	for _, address := range []string{"http://forge.home:3000/", "https://model.home:8443/"} {
		if status, body := get(t, client, address, send); status != http.StatusOK || body != credential.Placeholder {
			t.Errorf("%s: %d %q", address, status, body)
		}
	}
	for _, address := range []string{"http://forge.home:3001/", "http://model.home:8443/"} {
		if status, body := get(t, client, address, nil); status != http.StatusForbidden {
			t.Errorf("%s: %d %q", address, status, body)
		}
	}
	if response, err := client.Get("https://forge.home:3000/"); err == nil {
		response.Body.Close()
		t.Errorf("https://forge.home:3000/: %d", response.StatusCode)
	}
}

func newCompanyProxy(t *testing.T) (through func(*http.Request) (*url.URL, error), asked chan string) {
	t.Helper()
	asked = make(chan string, 64)
	company := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked <- r.Host
		near, far := net.Pipe()
		go func() {
			defer far.Close()
			if _, err := http.ReadRequest(bufio.NewReader(far)); err == nil {
				_, _ = io.WriteString(far, "HTTP/1.1 200 OK\r\nContent-Length: 7\r\nConnection: close\r\n\r\nreached")
			}
		}()
		splice(r.Context(), w, near)
	}))
	t.Cleanup(company.Close)
	address, err := url.Parse(company.URL)
	if err != nil {
		t.Fatal(err)
	}
	return http.ProxyURL(address), asked
}

func TestADockerRunnerBehindACompanyProxyStaysAsItIs(t *testing.T) {
	n := newNetwork(t, Options{PublicOnly: true}, nil)
	through, asked := newCompanyProxy(t)
	n.proxy.through = through
	for _, target := range []string{"wiki.corp.example.test:80", "localhost:4711", "app.localhost:4711", "2130706433:4711"} {
		for _, method := range methods {
			if status, shown := n.ask(t, method, target); status != http.StatusOK || len(asked) != 1 {
				t.Errorf("%s %s: %d %q, and the company proxy was asked %d times, want once", method, target, status, shown, len(asked))
			}
			for len(asked) > 0 {
				if got := <-asked; got != target {
					t.Errorf("%s: the company proxy was asked for %s, want %s", method, got, target)
				}
			}
		}
	}
	for _, target := range []string{"127.0.0.1:4711", "[::1]:4711", homeAddress + ":80", "169.254.169.254:80"} {
		n.mustRefuse(t, target)
	}
	if len(asked) != 0 {
		t.Errorf("the company proxy was asked for %s", <-asked)
	}
}

func TestBehindACompanyProxyARunnerRefusesAddressesAndPassesNamesOn(t *testing.T) {
	n := newNetwork(t, Options{PublicOnly: true, ReachSetting: reachSetting, Reach: []string{ownAddress + ":9000"}}, map[string][][]string{"wiki.corp.example.test": always("10.0.0.7")})
	through, asked := newCompanyProxy(t)
	n.proxy.through = through
	for _, target := range []string{
		"127.0.0.1:4711", "[::1]:4711", "[::ffff:127.0.0.1]:4711", "0.0.0.0:4711", homeAddress + ":80", "169.254.169.254:80",
		"2130706433:4711", "0x7f000001:4711", "0x7f.1:4711", "127.1:4711", "017700000001:4711", "127.0.0.1.:4711",
		"localhost:4711", "localhost.:4711", "tsune.localhost:4711",
	} {
		n.mustRefuse(t, target)
		if len(asked) != 0 {
			t.Errorf("the company proxy was asked for %s", <-asked)
			for len(asked) != 0 {
				<-asked
			}
		}
	}
	for _, target := range []string{"wiki.corp.example.test:80", ownAddress + ":9000"} {
		for _, method := range methods {
			status, shown := n.ask(t, method, target)
			if status != http.StatusOK || len(asked) != 1 {
				t.Errorf("%s %s: %d %q, and the company proxy was asked %d times", method, target, status, shown, len(asked))
				continue
			}
			if got := <-asked; got != target {
				t.Errorf("%s: the company proxy was asked for %s, want %s", method, got, target)
			}
		}
	}
	if len(n.lookups) != 0 {
		t.Errorf("the runner looked up %q, which the company proxy does", n.lookups)
	}
}
