package e2e

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"connectrpc.com/connect"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/api/tsune/v1/tsunev1connect"
	"github.com/LeonBerner/tsune/internal/database"
	"github.com/LeonBerner/tsune/internal/jobs"
	jobstore "github.com/LeonBerner/tsune/internal/jobs/store"
)

func TestOnANewMachineAJobPassesWithNoSettingsFileOfTheServer(t *testing.T) {
	found := prepare(t, options{claude: claudeScript, noFactory: true})
	home := t.TempDir()
	folder := filepath.Join(home, ".tsune")
	tsune := func(args ...string) *exec.Cmd {
		command := exec.Command(filepath.Join(tsuneBin, "tsune"), args...)
		command.Dir = t.TempDir()
		command.Env = append(os.Environ(), "HOME="+home, "TSUNE_LISTEN=127.0.0.1:0", "TSUNE_URL=", "TSUNE_TOKEN=", "DATABASE_URL=")
		return command
	}
	server, log := tsune("start"), &lockedBuffer{}
	server.Stdout, server.Stderr = log, log
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() { _ = server.Wait(); close(exited) }()
	t.Cleanup(func() {
		_ = server.Process.Signal(os.Interrupt)
		<-exited
		if t.Failed() {
			t.Logf("log of the server:\n%s", log)
		}
	})
	var address string
	eventually(t, "the server to listen", func() bool {
		select {
		case <-exited:
			t.Fatalf("the server ended:\n%s", log)
		default:
		}
		if match := regexp.MustCompile(`listening on http://(\S+)`).FindStringSubmatch(log.String()); match != nil {
			address = match[1]
		}
		return address != ""
	})
	token, err := os.ReadFile(filepath.Join(folder, "state", "commands.token"))
	if err != nil {
		t.Fatal(err)
	}
	db, err := database.Open(filepath.Join(folder, "state", "jobs.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := &system{db: db, store: jobstore.New(db), remote: found.remote, output: found.output, github: found.github, address: address, token: strings.TrimSpace(string(token))}

	request := &tsunev1.CreateJobRequest{Key: "first", Repository: "owner/repo", Work: &tsunev1.CreateJobRequest_Prompt{Prompt: "Add a thing"}}
	if _, err := s.jobClient().CreateJob(t.Context(), withToken(connect.NewRequest(request), s.token)); connect.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "not connected") {
		t.Fatalf("err = %v, want no job on a repository that nobody named", err)
	}
	setup := tsunev1connect.NewSetupServiceClient(http.DefaultClient, "http://"+address+"/api")
	if _, err := setup.AddProject(t.Context(), withToken(connect.NewRequest(&tsunev1.AddProjectRequest{Repository: "owner/repo"}), s.token)); err != nil {
		t.Fatal(err)
	}

	runnerToken, err := tsune("token", "create", "runner-1", "--runner").Output()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	_, runnerLog, runnerDone := found.runRunner(t, ctx, address, strings.TrimSpace(string(runnerToken)))
	defer func() {
		cancel()
		if err := <-runnerDone; err != nil {
			t.Error(err)
		}
		if t.Failed() {
			t.Logf("log of the runner:\n%s", runnerLog)
		}
	}()

	job := s.waitForState(t, s.createJob(t, request).Id, jobs.PRReady)
	if job.PRNumber != 7 || len(s.github.Merged()) != 0 {
		t.Errorf("pull request %d, merged %v; want an open pull request that waits for the person", job.PRNumber, s.github.Merged())
	}
	if entries, err := os.ReadDir(folder); err != nil || len(entries) != 1 {
		t.Errorf("the folder holds %v, err = %v; want only state", entries, err)
	}
}
