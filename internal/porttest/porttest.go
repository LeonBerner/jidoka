// Package porttest keeps the tests away from the default port, where a person can have a control plane.
package porttest

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
)

const DefaultPort = "7331"

var ErrDefaultPort = errors.New("a test must not reach the default port, where a person can have a server")

var (
	mu      sync.Mutex
	refused []string
)

// Refuse covers each client of this process that uses http.DefaultTransport or a clone of it. A program that
// is not built with this package, such as the curl of a step, needs an address of its own.
func Refuse() { refuse(func(string) {}) }

// RefuseIn is for another program that a test starts. It also writes each refusal to the file, because the
// test cannot see it.
func RefuseIn(report string) {
	refuse(func(line string) {
		file, err := os.OpenFile(report, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o666)
		if err != nil {
			return
		}
		defer file.Close()
		_, _ = file.WriteString(line + "\n")
	})
}

func refuse(report func(line string)) {
	transport := http.DefaultTransport.(*http.Transport)
	dial := transport.DialContext
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		if _, port, _ := net.SplitHostPort(address); port != DefaultPort {
			return dial(ctx, network, address)
		}
		line := fmt.Sprintf("%s asked for %s", strings.Join(os.Args, " "), address)
		mu.Lock()
		defer mu.Unlock()
		refused = append(refused, line)
		report(line)
		return nil, ErrDefaultPort
	}
}

// Code turns the exit code of the tests into a failure when this process, or a program that wrote the
// report, was refused. A test can pass although a request of it failed.
func Code(code int, report string) int {
	mu.Lock()
	defer mu.Unlock()
	lines := strings.Join(refused, "\n")
	if body, err := os.ReadFile(report); err == nil {
		lines += string(body)
	}
	if lines == "" {
		return code
	}
	fmt.Fprintf(os.Stderr, "a test asked for something of a person:\n%s\n", lines)
	return max(code, 1)
}

// ExpectRefusals is for a test of the guard itself.
func ExpectRefusals(t *testing.T) {
	mu.Lock()
	defer mu.Unlock()
	before := len(refused)
	t.Cleanup(func() {
		mu.Lock()
		defer mu.Unlock()
		refused = refused[:before]
	})
}
