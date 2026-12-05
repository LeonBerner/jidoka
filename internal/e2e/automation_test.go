package e2e

import (
	"bytes"
	"net/http"
	"path/filepath"
	"testing"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/api/jidoka/v1/jidokav1connect"
	"github.com/LeonBerner/jidoka/internal/tickets"
)

// installAutomation adds a weekday automation that runs the default preset.
func installAutomation(t *testing.T, directory string) {
	t.Helper()
	writeFile(t, filepath.Join(directory, "automations/tidy-readme.md"), "---\nschedule: \"0 9 * * 1-5\"\ntimezone: UTC\nrepo: owner/repo\npreset: default\n---\nTidy the README.\n", 0o600)
}

// CUJ 6: an automation run now starts a job that opens a pull request.
func TestAutomationRunsTheDefaultPreset(t *testing.T) {
	s := startWith(t, options{claude: claudeScript, factory: installAutomation})
	client := jidokav1connect.NewAutomationServiceClient(http.DefaultClient, "http://"+s.address+"/api")
	response, err := client.RunAutomation(t.Context(), withToken(connect.NewRequest(&jidokav1.RunAutomationRequest{Name: "tidy-readme"}), s.token))
	if err != nil || !response.Msg.Created {
		t.Fatalf("RunAutomation = %v, err = %v", response, err)
	}
	job := response.Msg.Job
	if job.Source != "schedule" || job.Pipeline != "default" {
		t.Fatalf("job = %v", job)
	}
	s.waitForState(t, job.Id, tickets.StateDone)
	if view := s.job(t, job.Id); view.PullRequest == nil {
		t.Fatalf("job = %v", view)
	}
	if prompt := s.read(t, "prompt"); !bytes.Contains([]byte(prompt), []byte("Tidy the README.")) {
		t.Fatalf("prompt = %q", prompt)
	}
}
