package controlplane_test

import (
	"strings"
	"testing"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/controlplane/planetest"
	"github.com/LeonBerner/jidoka/internal/identity"
)

func TestCreateAndRegenerateScopedBotTokensFromTheWebApp(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	create := func(name string, scope jidokav1.TokenScope) *jidokav1.CreateTokenResponse {
		return planetest.Must(t, p.Operator.Tokens.CreateToken, &jidokav1.CreateTokenRequest{Name: name, Role: jidokav1.TokenRole_TOKEN_ROLE_OPERATOR, Scope: scope})
	}
	bot := create("grokbot", jidokav1.TokenScope_TOKEN_SCOPE_RUN)
	if bot.Token.Name != "grokbot" || bot.Token.Role != jidokav1.TokenRole_TOKEN_ROLE_OPERATOR || bot.Token.Scope != jidokav1.TokenScope_TOKEN_SCOPE_RUN || !strings.HasPrefix(bot.Secret, identity.TokenPrefix) {
		t.Fatalf("grokbot = %v", bot.Token)
	}
	watcher := create("watcher", jidokav1.TokenScope_TOKEN_SCOPE_READ)
	if watcher.Token.Name != "watcher" || watcher.Token.Scope != jidokav1.TokenScope_TOKEN_SCOPE_READ {
		t.Fatalf("watcher = %v", watcher.Token)
	}

	scopes := map[string]jidokav1.TokenScope{}
	for _, token := range planetest.Must(t, p.Operator.Tokens.ListTokens, &jidokav1.ListTokensRequest{}).Tokens {
		scopes[token.Name] = token.Scope
	}
	if scopes["grokbot"] != jidokav1.TokenScope_TOKEN_SCOPE_RUN || scopes["watcher"] != jidokav1.TokenScope_TOKEN_SCOPE_READ || scopes[planetest.OperatorName] != jidokav1.TokenScope_TOKEN_SCOPE_FULL {
		t.Fatalf("scopes = %v", scopes)
	}

	reader, runs := p.WithToken(watcher.Secret), p.WithToken(bot.Secret)
	if result := callTool(t, reader, "get_stats", nil); result.IsError {
		t.Fatalf("read token get_stats failed: %s", result.Content[0].Text)
	}
	if text := mcpFailure(t, callTool(t, reader, "create_job", map[string]any{"key": "denied", "repository": "owner/repo", "prompt": "Denied"})); !strings.Contains(text, "permission_denied") {
		t.Fatalf("read token create_job = %s, want permission_denied", text)
	}
	if result := callTool(t, runs, "create_job", map[string]any{"key": "allowed", "repository": "owner/repo", "prompt": "Allowed"}); result.IsError {
		t.Fatalf("run token create_job failed: %s", result.Content[0].Text)
	}

	again := planetest.Must(t, p.Operator.Tokens.RegenerateToken, &jidokav1.RegenerateTokenRequest{Name: "grokbot"})
	if again.Secret == bot.Secret || again.Token.Role != jidokav1.TokenRole_TOKEN_ROLE_OPERATOR || again.Token.Scope != jidokav1.TokenScope_TOKEN_SCOPE_RUN {
		t.Fatalf("regenerated = %v", again.Token)
	}
}
