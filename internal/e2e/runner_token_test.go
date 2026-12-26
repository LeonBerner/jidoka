package e2e

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/LeonBerner/tsune/internal/database"
	jobstore "github.com/LeonBerner/tsune/internal/jobs/store"
)

var makesARunnerToken = regexp.MustCompile(`\(umask 077; tsune token create .+ --runner --config .+/config\.yaml > .+/state/runner\.token\)`)

func shell(t *testing.T, command string) (output string, err error) {
	t.Helper()
	shell := exec.Command("sh", "-c", command)
	shell.Dir = t.TempDir()
	body, err := shell.CombinedOutput()
	return string(body), err
}

func TestInitGivesTheCommandThatReplacesALostRunnerToken(t *testing.T) {
	for name, before := range map[string][]string{
		"the token is revoked":   {"tsune token revoke local"},
		"a second token is lost": {"tsune token create local-runner --runner", "tsune token revoke local"},
	} {
		t.Run(name, func(t *testing.T) {
			found := prepare(t, options{})
			address := freeAddress(t)
			configPath := found.writeConfig(t, options{}, address)
			runnerPath := filepath.Join(found.root, "runner.yaml")
			writeFile(t, runnerPath, fmt.Sprintf("control_plane: http://%s\ntoken_file: state/runner.token\ndata_directory: runner-data\nenv: [ANTHROPIC_API_KEY]\n", address), 0o600)
			run := func(command string) {
				t.Helper()
				if output, err := shell(t, command); err != nil {
					t.Fatalf("%s: %v\n%s", command, err, output)
				}
			}
			db, err := database.Open(filepath.Join(found.root, "jobs.db"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = db.Close() })
			initCommand, config := "tsune init "+found.root, " --config "+configPath
			run(initCommand)
			if err := os.Remove(filepath.Join(found.root, "state", "runner.token")); err != nil {
				t.Fatal(err)
			}
			for _, command := range before {
				run(command + config)
			}

			refusal, err := shell(t, initCommand)
			command := makesARunnerToken.FindString(refusal)
			if err == nil || command == "" {
				t.Fatalf("err = %v; want init to stop with the command that makes a new token:\n%s", err, refusal)
			}
			run(command)
			run(initCommand)

			c := &crashable{configPath: configPath, system: &system{db: db, store: jobstore.New(db), log: &lockedBuffer{}, runnerLog: &lockedBuffer{}, address: address}}
			c.start(t)
			t.Cleanup(c.stop)
			c.startRunnerProcess(t, runnerPath)
			eventually(t, "the runner to connect", func() bool {
				return strings.Contains(c.runnerLog.String(), "connected to the control plane at")
			})
		})
	}
}
