package controlplane_test

import (
	"strings"
	"testing"

	"connectrpc.com/connect"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/internal/controlplane/planetest"
	"github.com/LeonBerner/tsune/internal/identity"
	"github.com/LeonBerner/tsune/internal/jobs/record"
)

func TestCreateAndRegenerateScopedBotTokensFromTheWebApp(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	create := func(name string, scope tsunev1.TokenScope) *tsunev1.CreateTokenResponse {
		return planetest.Must(t, p.Operator.Tokens.CreateToken, &tsunev1.CreateTokenRequest{Name: name, Role: tsunev1.TokenRole_TOKEN_ROLE_OPERATOR, Scope: scope})
	}
	bot := create("grokbot", tsunev1.TokenScope_TOKEN_SCOPE_RUN)
	if bot.Token.Name != "grokbot" || bot.Token.Role != tsunev1.TokenRole_TOKEN_ROLE_OPERATOR || bot.Token.Scope != tsunev1.TokenScope_TOKEN_SCOPE_RUN || !strings.HasPrefix(bot.Secret, identity.TokenPrefix) {
		t.Fatalf("grokbot = %v", bot.Token)
	}
	watcher := create("watcher", tsunev1.TokenScope_TOKEN_SCOPE_READ)
	if watcher.Token.Name != "watcher" || watcher.Token.Scope != tsunev1.TokenScope_TOKEN_SCOPE_READ {
		t.Fatalf("watcher = %v", watcher.Token)
	}

	scopes := map[string]tsunev1.TokenScope{}
	for _, token := range planetest.Must(t, p.Operator.Tokens.ListTokens, &tsunev1.ListTokensRequest{}).Tokens {
		scopes[token.Name] = token.Scope
	}
	if scopes["grokbot"] != tsunev1.TokenScope_TOKEN_SCOPE_RUN || scopes["watcher"] != tsunev1.TokenScope_TOKEN_SCOPE_READ || scopes[planetest.OperatorName] != tsunev1.TokenScope_TOKEN_SCOPE_FULL {
		t.Fatalf("scopes = %v", scopes)
	}

	reader, runs := p.WithToken(watcher.Secret), p.WithToken(bot.Secret)
	if _, err := planetest.Call(t, reader.Insights.GetStats, &tsunev1.GetStatsRequest{}); err != nil {
		t.Fatalf("read token GetStats failed: %v", err)
	}
	if _, err := planetest.Call(t, reader.Jobs.CreateJob, planetest.NewJob("denied")); planetest.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("read token CreateJob = %v, want permission_denied", err)
	}
	created, err := planetest.Call(t, runs.Jobs.CreateJob, planetest.NewJob("allowed"))
	if err != nil || created.Job.Source != record.OriginAPI || created.Job.CreatedBy != "grokbot" {
		t.Fatalf("run token CreateJob = %v, %v", created, err)
	}
	if _, err := planetest.Call(t, reader.Jobs.CancelJob, &tsunev1.CancelJobRequest{JobId: created.Job.Id}); planetest.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("read token CancelJob = %v, want permission_denied", err)
	}

	planetest.Must(t, runs.Jobs.CancelJob, &tsunev1.CancelJobRequest{JobId: created.Job.Id})
	if rerun := planetest.Must(t, runs.Jobs.RerunJob, &tsunev1.RerunJobRequest{JobId: created.Job.Id}); rerun.Job.State != tsunev1.JobState_JOB_STATE_QUEUED {
		t.Fatalf("run token RerunJob = %v", rerun.Job)
	}
	for _, action := range []string{"job.started", "job.cancelled", "job.rerun"} {
		if !audited(p, action, created.Job.Id, "grokbot") {
			t.Errorf("no %s audit record for %s by grokbot in %+v", action, created.Job.Id, p.Log.Audit(action))
		}
	}

	again := planetest.Must(t, p.Operator.Tokens.RegenerateToken, &tsunev1.RegenerateTokenRequest{Name: "grokbot"})
	if again.Secret == bot.Secret || again.Token.Role != tsunev1.TokenRole_TOKEN_ROLE_OPERATOR || again.Token.Scope != tsunev1.TokenScope_TOKEN_SCOPE_RUN {
		t.Fatalf("regenerated = %v", again.Token)
	}
}
