package egress

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestAStepThatRepeatsARefusedRequestDoesNotFillTheLog(t *testing.T) {
	n := newNetwork(t, Options{PublicOnly: true, ReachSetting: reachSetting}, nil)
	for range 50 {
		n.mustRefuse(t, "10.0.0.1:80")
	}
	if got := strings.Count(n.log.String(), "\n"); got != 1 {
		t.Errorf("the log has %d lines after one address, want one for both methods:\n%s", got, n.log)
	}
	for port := range 100 {
		n.mustRefuse(t, fmt.Sprintf("10.0.0.1:%d", 1000+port))
	}
	lines := strings.Split(strings.TrimSpace(n.log.String()), "\n")
	if len(lines) != maxLoggedRefusals+1 || !strings.Contains(lines[len(lines)-1], "logs no more") {
		t.Errorf("the log has %d lines, and the last one is %q", len(lines), lines[len(lines)-1])
	}
	n.run = n.proxy.Open(nil)
	before := len(n.log.String())
	n.mustRefuse(t, "10.0.0.1:80")
	if !strings.Contains(n.log.String()[before:], "10.0.0.1:80") {
		t.Error("the log has nothing of the next run")
	}
}

func TestTheLogOfARefusalHoldsNoSecretOfTheRequest(t *testing.T) {
	n := newNetwork(t, Options{PublicOnly: true, ReachSetting: reachSetting}, nil)
	client := clientOf(n.run.Access(n.address))
	status, _ := get(t, client, "http://person:hidden-password@10.0.0.1/hidden-path?token=hidden-value", func(r *http.Request) { r.Header.Set("X-Api-Key", "hidden-header") })
	if text := n.log.String(); status != http.StatusForbidden || !strings.Contains(text, "10.0.0.1:80") || strings.Contains(text, "hidden") || strings.Contains(text, n.run.password) {
		t.Errorf("%d, and the log has %q", status, text)
	}
}

func TestAPublicAddressOfThisMachineDoesNotOpenItsControlPlane(t *testing.T) {
	const own = "2606:4700::20"
	n := newNetwork(t, Options{PublicOnly: true, ReachSetting: reachSetting, ControlPlane: "127.0.0.1:4711"}, map[string][][]string{
		"mac.example.test": always(own),
		"web.example.test": always(webAddress),
	})
	n.proxy.own = func() ([]netip.Addr, error) { return []netip.Addr{netip.MustParseAddr(own)}, nil }
	n.mustRefuse(t, "["+own+"]:4711")
	n.mustRefuse(t, "mac.example.test:4711")
	n.mustOpen(t, "web.example.test:4711", webAddress+":4711")
	n.mustOpen(t, "mac.example.test:443", "["+own+"]:443")
}

func TestReachStaysClosedWhenTheControlPlaneIsUnknown(t *testing.T) {
	options := Options{PublicOnly: true, ReachSetting: reachSetting, ControlPlane: "tsune.home:4711", Reach: []string{"nas.home:4711", "nas.home:5001"}}
	answers := map[string][][]string{"nas.home": always(homeAddress)}
	n := newNetwork(t, options, answers)
	n.mustRefuse(t, "nas.home:4711")
	n.mustOpen(t, "nas.home:5001", homeAddress+":5001")
	answers["tsune.home"] = always(planeAddress)
	n = newNetwork(t, options, answers)
	n.mustOpen(t, "nas.home:4711", homeAddress+":4711")
	n.proxy.own = func() ([]netip.Addr, error) { return nil, errors.New("no answer") }
	n.mustRefuse(t, "nas.home:4711")
}

func TestTheProxyRefusesToStartWithAWrongReach(t *testing.T) {
	for _, options := range []Options{
		{PublicOnly: true, Reach: []string{"forge.home"}},
		{PublicOnly: true, Reach: []string{"localhost:4711"}, ControlPlane: "127.0.0.1:4711"},
		{PublicOnly: true, ControlPlane: "127.0.0.1"},
	} {
		if proxy, err := New(options); err == nil {
			proxy.Close()
			t.Errorf("%+v passed", options)
		}
	}
}

func TestAnAddressThatDoesNotAnswerDoesNotHoldUpTheNextOne(t *testing.T) {
	proxy, err := New(Options{PublicOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer proxy.Close()
	near, far := net.Pipe()
	defer far.Close()
	proxy.lookup = func(context.Context, string, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("2606:4700::1"), netip.MustParseAddr("2606:4700::2"), netip.MustParseAddr(webAddress)}, nil
	}
	ended := make(chan struct{})
	proxy.connect = func(ctx context.Context, _, address string) (net.Conn, error) {
		switch address {
		case "[2606:4700::1]:443":
			<-ctx.Done()
			close(ended)
			return nil, ctx.Err()
		case "[2606:4700::2]:443":
			return nil, errors.New("no route")
		}
		return near, nil
	}
	start := time.Now()
	conn, err := proxy.dialChecked(t.Context(), nil, "web.example.test:443")
	if err != nil || conn != near || time.Since(start) > dialTimeout/2 {
		t.Fatalf("%v, %v after %s", conn, err, time.Since(start))
	}
	<-ended
	proxy.connect = func(context.Context, string, string) (net.Conn, error) { return nil, errors.New("no route") }
	if _, err := proxy.dialChecked(t.Context(), nil, "web.example.test:443"); err != errUnavailable {
		t.Fatalf("err = %v", err)
	}
}
