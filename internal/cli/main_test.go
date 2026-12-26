package cli

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LeonBerner/tsune/internal/config"
	"github.com/LeonBerner/tsune/internal/splittest"
)

const (
	asTsuneEnv  = "TSUNE_TEST_AS_TSUNE"
	defaultPort = "7331"
)

var errDefaultPort = errors.New("a test must not reach the default port, where a person can have a server")

func TestMain(m *testing.M) {
	refuseTheDefaultPort()
	if os.Getenv(asTsuneEnv) != "" {
		os.Exit(Execute(context.Background(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr, "test"))
	}
	home, err := os.MkdirTemp("", "tsune-cli-home-")
	if err != nil {
		panic(err)
	}
	for name, value := range map[string]string{"HOME": home, config.ListenEnv: "127.0.0.1:0"} {
		if err := os.Setenv(name, value); err != nil {
			panic(err)
		}
	}
	code := splittest.Main(m)
	_ = os.RemoveAll(home)
	os.Exit(code)
}

func refuseTheDefaultPort() {
	transport := http.DefaultTransport.(*http.Transport)
	dial := transport.DialContext
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		if _, port, _ := net.SplitHostPort(address); port == defaultPort {
			return nil, errDefaultPort
		}
		return dial(ctx, network, address)
	}
}

func TestNoTestReachesTheServerOrTheFolderOfAPerson(t *testing.T) {
	configPath := writeConfigFile(t, t.TempDir(), "config.yaml", "server:\n  listen: 127.0.0.1:"+defaultPort+"\n")
	settings, err := loadConfig(&commandOptions{configPath: configPath})
	if err != nil || settings.Server.Listen != "127.0.0.1:0" {
		t.Errorf("a start in a test listens on %s, err = %v", settings.Server.Listen, err)
	}
	for name, client := range map[string]*http.Client{
		"the default client": http.DefaultClient,
		"a clone":            {Transport: http.DefaultTransport.(*http.Transport).Clone()},
	} {
		if response, err := client.Get("http://127.0.0.1:" + defaultPort); !errors.Is(err, errDefaultPort) {
			t.Errorf("%s: response = %v, err = %v; want a refusal before the request", name, response, err)
		}
	}
	if home, err := os.UserHomeDir(); err != nil || !strings.HasPrefix(filepath.Base(home), "tsune-cli-home-") {
		t.Errorf("the home of a test is %s, err = %v", home, err)
	}
}
