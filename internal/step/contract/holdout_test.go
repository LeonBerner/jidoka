package contract

import (
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

func TestReadHoldoutTakesOnlyWhatJidokaHoldoutWrites(t *testing.T) {
	for _, test := range []struct {
		name, body string
		ok         bool
	}{
		{name: "passed", body: `{"pull_request":7,"files":["a_test.go"],"command":["go","test"],"exit_code":0,"passed":true,"output":"ok"}`, ok: true},
		{name: "failed", body: `{"pull_request":7,"files":["a_test.go"],"command":["go","test"],"exit_code":1,"passed":false}`, ok: true},
		{name: "none", body: `{"pull_request":7,"exit_code":0,"passed":false}`, ok: true},
		{name: "no pull request", body: `{"exit_code":0,"passed":false}`, ok: true},
		{name: "passed with a failing exit code", body: `{"pull_request":7,"files":["a_test.go"],"command":["go","test"],"exit_code":1,"passed":true}`},
		{name: "files but no command", body: `{"pull_request":7,"files":["a_test.go"],"exit_code":0,"passed":true}`},
		{name: "files but no pull request", body: `{"files":["a_test.go"],"command":["go","test"],"exit_code":0,"passed":true}`},
		{name: "a result with no files", body: `{"pull_request":7,"exit_code":0,"passed":true}`},
		{name: "a file over two lines", body: `{"pull_request":7,"files":["a\nb_test.go"],"command":["go","test"],"exit_code":0,"passed":true}`},
		{name: "an unknown field", body: `{"pull_request":7,"exit_code":0,"passed":false,"verdict":"pass"}`},
		{name: "two objects", body: `{"exit_code":0,"passed":false}{}`},
		{name: "too much output", body: `{"pull_request":7,"files":["a_test.go"],"command":["go","test"],"exit_code":1,"passed":false,"output":"` + strings.Repeat("x", runnerv1.MaxHoldoutOutput+1) + `"}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := ParseHoldout([]byte(test.body))
			if (err == nil) != test.ok {
				t.Fatalf("ParseHoldout = %v, want ok %t", err, test.ok)
			}
		})
	}
}
