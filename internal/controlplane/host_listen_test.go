package controlplane

import "testing"

func TestIsLoopbackListen(t *testing.T) {
	cases := map[string]bool{
		"127.0.0.1:7331":  true,
		"127.0.0.5:7331":  true,
		"[::1]:7331":      true,
		"localhost:7331":  true,
		"LOCALHOST:7331":  true,
		"10.0.0.5:7331":   false,
		"0.0.0.0:7331":    false,
		"[::]:7331":       false,
		":7331":           false,
		"example.com:443": false,
	}
	for listen, want := range cases {
		if got := isLoopbackListen(listen); got != want {
			t.Errorf("isLoopbackListen(%q) = %v, want %v", listen, got, want)
		}
	}
}
