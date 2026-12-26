package cli

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/api/tsune/v1/tsunev1connect"
	"github.com/LeonBerner/tsune/internal/fakegh"
)

const storedLogin = "stored-login-of-octo"

func signedInMachine(t *testing.T) (folder string, github *fakegh.GitHub) {
	t.Helper()
	folder = newMachine(t)
	t.Setenv("GH_TOKEN", "")
	github = fakegh.Install(t, "octo")
	github.SetStoredLogin(storedLogin)
	return folder, github
}

func usesOfTheLogin(github *fakegh.GitHub) (calls []string) {
	all := github.Calls()
	for index, token := range github.Tokens() {
		if token == "" || token == storedLogin {
			calls = append(calls, "gh "+all[index])
		}
	}
	return calls
}

func wantLoginUnused(t *testing.T, github *fakegh.GitHub) {
	t.Helper()
	if calls := usesOfTheLogin(github); len(calls) != 0 {
		t.Errorf("Tsune used the login of the person with no yes: %q", calls)
	}
}

func runUntil(t *testing.T, said string, args ...string) (code int, output string) {
	t.Helper()
	reader, writer := io.Pipe()
	ended := make(chan int, 1)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	go func() {
		ended <- Execute(ctx, args, strings.NewReader(""), io.Discard, writer, "test")
		_ = writer.Close()
	}()
	var seen strings.Builder
	buffer := make([]byte, 4<<10)
	for {
		count, err := reader.Read(buffer)
		seen.Write(buffer[:count])
		if strings.Contains(seen.String(), said) {
			cancel()
		}
		if err != nil {
			return <-ended, seen.String()
		}
	}
}

func TestAServerThatOnlyKnowsItsAccountNeverUsesTheLogin(t *testing.T) {
	folder, github := signedInMachine(t)
	configPath := writeConfigFile(t, folder, "config.yaml", "github:\n  handle: tsune-bot\n  repositories: [owner/repo]\n")
	server := startWith(t)
	client := tsunev1connect.NewSetupServiceClient(http.DefaultClient, server.url+"/api")
	request := connect.NewRequest(&tsunev1.GetGitHubSettingsRequest{Refresh: true})
	request.Header().Set("Authorization", "Bearer "+readTokenFile(t, configPath))
	response, err := client.GetGitHubSettings(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	server.wait(t)
	if repositories := response.Msg.Repositories; len(repositories) != 1 || !strings.Contains(repositories[0].Problem, "GH_TOKEN") {
		t.Errorf("repositories = %v, want one with a problem that names GH_TOKEN", repositories)
	}
	wantLoginUnused(t, github)
}

func TestARunnerOnItsOwnNeverUsesTheLogin(t *testing.T) {
	folder, github := signedInMachine(t)
	writeConfigFile(t, folder, "state/runner.token", "token\n")
	writeConfigFile(t, folder, "runner.yaml", "control_plane: http://127.0.0.1:1\nlogin: true\n")
	if code, output := runUntil(t, "runner connecting to", "runner", "start"); code != 0 {
		t.Errorf("code = %d, output = %q", code, output)
	}
	wantLoginUnused(t, github)
}
