package porttest

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	Refuse()
	os.Exit(Code(m.Run(), ""))
}

func TestARequestToTheDefaultPortFailsTheTestsEvenWhenNobodyLooksAtIt(t *testing.T) {
	ExpectRefusals(t)
	for name, client := range map[string]*http.Client{
		"the default transport": {Timeout: 5 * time.Second},
		"a clone":               {Timeout: 5 * time.Second, Transport: http.DefaultTransport.(*http.Transport).Clone()},
	} {
		// Nobody answers at this address for documentation, so a guard that fails cannot reach the server of a person.
		if response, err := client.Get("http://192.0.2.1:" + DefaultPort); !errors.Is(err, ErrDefaultPort) {
			t.Errorf("%s: response = %v, err = %v; want a refusal before the request", name, response, err)
		}
	}
	if code := Code(0, ""); code != 1 {
		t.Errorf("code = %d, want 1", code)
	}
	if code := Code(2, ""); code != 2 {
		t.Errorf("code = %d, want the code of the tests", code)
	}
}

func TestAReportOfAnotherProgramFailsTheTests(t *testing.T) {
	report := filepath.Join(t.TempDir(), "refused")
	if code := Code(0, report); code != 0 {
		t.Errorf("code = %d, want 0 without a report", code)
	}
	if err := os.WriteFile(report, []byte("tsune runner start asked for 127.0.0.1:7331\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code := Code(0, report); code != 1 {
		t.Errorf("code = %d, want 1", code)
	}
}

func TestAnotherPortStaysOpen(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	response, err := http.Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if code := Code(0, ""); code != 0 || strings.HasSuffix(server.URL, ":"+DefaultPort) {
		t.Errorf("code = %d for %s, want 0", code, server.URL)
	}
}
