package egress

import (
	"net/http"
	"testing"
)

func TestAToolOfTsuneGoesAroundTheProxyOnlyForAHostInNoProxy(t *testing.T) {
	const proxy = "http://run:x@127.0.0.1:1"
	for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy"} {
		t.Setenv(name, proxy)
	}
	for _, test := range []struct {
		direct, address, want string
	}{
		{"", "http://127.0.0.1:3000/", proxy},
		{"", "https://localhost:3000/", proxy},
		{"localhost,::1", "http://127.0.0.1:3000/", proxy},
		{"localhost,::1", "https://127.0.0.1:3000/", proxy},
		{"127.0.0.1,::1", "http://localhost:3000/", proxy},
		{"localhost,127.0.0.1", "http://[::1]:3000/", proxy},
		{"localhost,127.0.0.1,::1", "http://127.0.0.1:3000/", ""},
		{"localhost,127.0.0.1,::1", "http://localhost:3000/", ""},
		{"localhost,127.0.0.1,::1", "https://[::1]:3000/", ""},
		{"localhost,127.0.0.1,::1", "http://app.localhost:3000/", ""},
		{"localhost,127.0.0.1,::1", "https://app.localhost:3000/", ""},
		{"127.0.0.1,::1", "http://git.localhost:3000/", proxy},
		{"localhost,127.0.0.1,::1", "http://0.0.0.0:3000/", proxy},
	} {
		t.Setenv("NO_PROXY", test.direct)
		t.Setenv("no_proxy", test.direct)
		transport, err := StepTransport()
		if err != nil {
			t.Fatal(err)
		}
		request, err := http.NewRequest(http.MethodGet, test.address, nil)
		if err != nil {
			t.Fatal(err)
		}
		got, err := transport.Proxy(request)
		if err != nil {
			t.Fatal(err)
		}
		shown := ""
		if got != nil {
			shown = got.String()
		}
		if shown != test.want {
			t.Errorf("NO_PROXY=%q: %s goes through %q, want %q", test.direct, test.address, shown, test.want)
		}
	}
}
