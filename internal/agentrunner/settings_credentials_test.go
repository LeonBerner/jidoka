package agentrunner

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestACredentialsValueComesFromItsVariableOrItsFile(t *testing.T) {
	_, _, err := completeBody(t, runnerBase+"credentials:\n  - {name: JIDOKA_TEST, hosts: [a.example.com]}\n")
	if err == nil || !strings.Contains(err.Error(), "Jidoka sets JIDOKA_TEST itself") {
		t.Fatalf("error = %v", err)
	}
	runner, directory, err := completeBody(t, runnerBase+"credentials:\n  - {name: A_KEY, hosts: [API.example.com, \"b.example.com:8443\"]}\n  - {name: B_KEY, hosts: [b.example.com], file: b.key}\n")
	if err != nil {
		t.Fatal(err)
	}
	if hosts := strings.Join(runner.Credentials[0].Hosts, " "); hosts != "api.example.com b.example.com:8443" {
		t.Fatalf("hosts = %q", hosts)
	}
	t.Setenv("A_KEY", "")
	if err := runner.CheckCredentials(); err == nil || !strings.Contains(err.Error(), "A_KEY is not set") || !strings.Contains(err.Error(), "b.key") {
		t.Fatalf("error = %v", err)
	}
	t.Setenv("A_KEY", "from the environment")
	for _, want := range []string{"first", "second"} {
		writeTestFile(t, filepath.Join(directory, "b.key"), want+"\n")
		if err := runner.CheckCredentials(); err != nil {
			t.Fatal(err)
		}
		if value, err := runner.Credentials[1].Value(); err != nil || value != want {
			t.Fatalf("value = %q, %v; want %q", value, err, want)
		}
	}
	writeTestFile(t, filepath.Join(directory, "b.key"), "two\nlines\n")
	if err := runner.CheckCredentials(); err == nil || !strings.Contains(err.Error(), "more than one line") {
		t.Fatalf("error = %v", err)
	}
}
