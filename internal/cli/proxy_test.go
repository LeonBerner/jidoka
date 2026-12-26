package cli

import (
	"net"
	"net/http"
	"os"
	"os/exec"
	"testing"
)

func TestACommandKeepsToTheProxySettingsOfTheEnvironment(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for name, noProxy := range map[string]string{"HTTPS_PROXY": "", "NO_PROXY": "0.0.0.0"} {
		t.Run(name, func(t *testing.T) {
			asked := make(chan string, 10)
			proxy := httptestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				asked <- "proxy " + r.Method + " " + r.Host
				w.WriteHeader(http.StatusBadGateway)
			}))
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = listener.Close() })
			go func() {
				for {
					connection, err := listener.Accept()
					if err != nil {
						return
					}
					asked <- "the address itself"
					_ = connection.Close()
				}
			}()
			_, port, _ := net.SplitHostPort(listener.Addr().String())
			// Go uses no proxy for a loopback address, and 0.0.0.0 reaches this machine without being one.
			address := "0.0.0.0:" + port
			command := exec.CommandContext(t.Context(), executable, "job", "list", "--url", "https://"+address, "--token", secretToken)
			command.Env = append(os.Environ(), asTsuneEnv+"=1", "HTTPS_PROXY="+proxy, "https_proxy="+proxy, "NO_PROXY="+noProxy, "no_proxy="+noProxy)

			said, err := command.CombinedOutput()

			want := "the address itself"
			if noProxy == "" {
				want = "proxy CONNECT " + address
			}
			select {
			case got := <-asked:
				if err == nil || got != want {
					t.Errorf("the command asked %q first, want %q; it says %s", got, want, said)
				}
			default:
				t.Errorf("the command asked nobody, want %q; it says %s", want, said)
			}
		})
	}
}
