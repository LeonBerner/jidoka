package redirect

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTheDefaultPortAndTheCaseOfAHostAreTheSameAddress(t *testing.T) {
	for from, to := range map[string]string{
		"https://forge.example/a":     "https://forge.example:443/b",
		"http://forge.example:80/a":   "http://forge.example/b",
		"https://Forge.Example:444/a": "https://forge.example:444/b",
	} {
		if err := WithinAddress(request(t, http.MethodGet, to), []*http.Request{request(t, http.MethodGet, from)}); err != nil {
			t.Errorf("from %s to %s: %v", from, to, err)
		}
	}
	if WithinAddress(request(t, http.MethodGet, "http://forge.example:443/b"), []*http.Request{request(t, http.MethodGet, "https://forge.example/a")}) == nil {
		t.Error("http at the port of https is the same address")
	}
}

func TestALetterThatOnlyLooksLikeAnotherIsAnotherHost(t *testing.T) {
	for host, other := range map[string]string{"service.example": "\u017fervice.example", "key.example": "\u212aey.example"} {
		if WithinAddress(request(t, http.MethodGet, "https://"+other), []*http.Request{request(t, http.MethodGet, "https://"+host)}) == nil {
			t.Errorf("%s is the same address as %s", other, host)
		}
	}
}

func TestACauseShowsNoAddress(t *testing.T) {
	for _, status := range []int{http.StatusFound, http.StatusTemporaryRedirect} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Location", "http://[private-broken/private-page?state=private-state")
			w.WriteHeader(status)
		}))
		client := &http.Client{CheckRedirect: WithinAddress}
		response, err := client.Do(request(t, http.MethodGet, server.URL+"/private-hook"))
		server.Close()
		if err == nil {
			response.Body.Close()
			t.Fatal("the client gave no error")
		}
		if said := Cause(err).Error(); said != "it redirects to an address that is not valid" {
			t.Errorf("the cause is %q", said)
		}
		_, err = client.Do(request(t, http.MethodGet, server.URL+"/private-hook"))
		if said := Cause(err).Error(); strings.Contains(said, "private") {
			t.Errorf("the cause of a failed connection is %q, which shows the path", said)
		}
	}
}

func TestAClientFollowsTenRedirects(t *testing.T) {
	page := request(t, http.MethodGet, "https://forge.example/a")
	var before []*http.Request
	for range 10 {
		before = append(before, page)
		if err := WithinAddress(page, before); err != nil {
			t.Fatalf("redirect %d: %v", len(before), err)
		}
	}
	if WithinAddress(page, append(before, page)) == nil {
		t.Error("the client follows redirect 11")
	}
}
