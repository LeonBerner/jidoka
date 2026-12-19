package forgeauth

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/LeonBerner/jidoka/internal/forge"
)

func parseEnv(t *testing.T, env []string) map[string]string {
	t.Helper()
	parsed := make(map[string]string, len(env))
	for _, entry := range env {
		key, value, ok := strings.Cut(entry, "=")
		if !ok {
			t.Fatalf("malformed env entry %q: missing '='", entry)
		}
		if _, exists := parsed[key]; exists {
			t.Fatalf("duplicate env key %q", key)
		}
		parsed[key] = value
	}
	return parsed
}

func parseGitConfig(t *testing.T, parsed map[string]string) [][2]string {
	t.Helper()
	rawCount, ok := parsed["GIT_CONFIG_COUNT"]
	if !ok {
		t.Fatal("missing GIT_CONFIG_COUNT")
	}
	count, err := strconv.Atoi(rawCount)
	if err != nil {
		t.Fatalf("invalid GIT_CONFIG_COUNT %q: %v", rawCount, err)
	}
	pairs := make([][2]string, count)
	for i := range count {
		keyName := "GIT_CONFIG_KEY_" + strconv.Itoa(i)
		valName := "GIT_CONFIG_VALUE_" + strconv.Itoa(i)
		key, ok := parsed[keyName]
		if !ok {
			t.Fatalf("missing %s", keyName)
		}
		val, ok := parsed[valName]
		if !ok {
			t.Fatalf("missing %s", valName)
		}
		pairs[i] = [2]string{key, val}
	}
	for k := range parsed {
		if strings.HasPrefix(k, "GIT_CONFIG_KEY_") || strings.HasPrefix(k, "GIT_CONFIG_VALUE_") {
			idxStr := k[strings.LastIndex(k, "_")+1:]
			idx, err := strconv.Atoi(idxStr)
			if err != nil || idx < 0 || idx >= count {
				t.Fatalf("unexpected git config env var %q for GIT_CONFIG_COUNT=%d", k, count)
			}
		}
	}
	return pairs
}

func repo(t *testing.T, text string) forge.RepoRef {
	t.Helper()
	parsed, err := forge.ParseRepo(text)
	if err != nil {
		t.Fatal(err)
	}
	return parsed
}

func extractCredentialHelper(t *testing.T, pairs [][2]string) string {
	t.Helper()
	for _, pair := range pairs {
		if pair[0] == "credential.helper" && pair[1] != "" {
			return pair[1]
		}
	}
	t.Fatal("missing non-empty credential.helper entry")
	return ""
}

func TestStepEnvironmentOnGitHub(t *testing.T) {
	const (
		token      = "ghs_secret_token_12345"
		repository = "LeonBerner/jidoka"
	)

	env, err := StepEnvironment(token, repo(t, repository), forge.Endpoint{Kind: forge.KindGitHub})
	if err != nil {
		t.Fatalf("StepEnvironment(%q, %q) unexpected error: %v", token, repository, err)
	}

	parsed := parseEnv(t, env)

	// gh's own variables stay, so factories that call gh keep working.
	wantStatic := map[string]string{
		"JIDOKA_FORGE_HOST":   "github.com",
		"JIDOKA_FORGE_KIND":   "github",
		"JIDOKA_FORGE_TOKEN":  token,
		"GH_TOKEN":            token,
		"GITHUB_TOKEN":        token,
		"GH_HOST":             "github.com",
		"GIT_TERMINAL_PROMPT": "0",
		"GIT_ASKPASS":         "",
		"SSH_ASKPASS":         "",
	}
	for key, want := range wantStatic {
		got, ok := parsed[key]
		if !ok {
			t.Errorf("missing env key %q", key)
			continue
		}
		if got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}

	pairs := parseGitConfig(t, parsed)
	helper := extractCredentialHelper(t, pairs)
	if !strings.HasPrefix(helper, "!") {
		t.Fatalf("credential helper %q must start with '!' shell prefix", helper)
	}

	wantPairs := [][2]string{
		{"credential.helper", ""},
		{"credential.helper", helper},
		{"credential.useHttpPath", "true"},
		{"http.extraHeader", ""},
		{"credential.https://github.com.helper", ""},
		{"credential.https://github.com.helper", helper},
		{"http.https://github.com/.extraHeader", ""},
		{"url.https://github.com/.insteadOf", "git@github.com:"},
		{"url.https://github.com/.insteadOf", "ssh://git@github.com/"},
	}
	if !slices.Equal(pairs, wantPairs) {
		t.Fatalf("git config pairs =\n%#v\nwant\n%#v", pairs, wantPairs)
	}

	wantEnvLen := len(wantStatic) + 1 + 2*len(wantPairs)
	if len(env) != wantEnvLen {
		t.Errorf("len(env) = %d, want %d", len(env), wantEnvLen)
	}

	for i, pair := range pairs {
		if strings.Contains(pair[0], token) || strings.Contains(pair[1], token) {
			t.Errorf("git config entry %d (%q) leaks token", i, pair[0])
		}
	}
}

func TestStepEnvironmentOffGitHub(t *testing.T) {
	const token = "forgejo_token_123"
	env, err := StepEnvironment(token, repo(t, "codeberg.org/team/app"), forge.Endpoint{Kind: forge.KindForgejo, APIURL: "https://codeberg.org/api/v1"})
	if err != nil {
		t.Fatal(err)
	}
	parsed := parseEnv(t, env)
	for key, want := range map[string]string{"JIDOKA_FORGE_HOST": "codeberg.org", "JIDOKA_FORGE_KIND": "forgejo", "JIDOKA_FORGE_API_URL": "https://codeberg.org/api/v1", "JIDOKA_FORGE_TOKEN": token} {
		if parsed[key] != want {
			t.Errorf("%s = %q, want %q", key, parsed[key], want)
		}
	}
	for _, key := range []string{"GH_TOKEN", "GITHUB_TOKEN", "GH_HOST"} {
		if _, ok := parsed[key]; ok {
			t.Errorf("%s is set off GitHub", key)
		}
	}
	pairs := parseGitConfig(t, parsed)
	helper := extractCredentialHelper(t, pairs)
	for _, want := range [][2]string{
		{"credential.https://codeberg.org.helper", helper},
		{"http.https://codeberg.org/.extraHeader", ""},
		{"url.https://codeberg.org/.insteadOf", "git@codeberg.org:"},
	} {
		if !slices.Contains(pairs, want) {
			t.Errorf("git config lacks %q in %q", want, pairs)
		}
	}
	for stdin, allowed := range map[string]bool{
		"protocol=https\nhost=codeberg.org\npath=team/app.git\n\n": true,
		"protocol=https\nhost=codeberg.org\npath=team/other\n\n":   false,
		"protocol=https\nhost=github.com\npath=team/app\n\n":       false,
	} {
		out, err := runShellHelper(t, env, helper, "get", stdin)
		if allowed != (err == nil) || allowed != (out == "username=x-access-token\npassword="+token+"\n") {
			t.Errorf("helper for %q = %q, %v; allowed = %v", stdin, out, err, allowed)
		}
	}
}

func TestStepEnvironmentRefusesAHostWithNoForge(t *testing.T) {
	env, err := StepEnvironment("token", repo(t, "codeberg.org/team/app"), forge.Endpoint{})
	if !errors.Is(err, forge.ErrNoForge) || env != nil {
		t.Fatalf("env = %v, err = %v", env, err)
	}
}

func TestStepEnvironmentRejectsInvalidTokens(t *testing.T) {
	cases := []struct {
		name  string
		token string
	}{
		{name: "empty", token: ""},
		{name: "carriage return", token: "ghs_abc\rdef"},
		{name: "leading carriage return", token: "\rghs_abc"},
		{name: "trailing carriage return", token: "ghs_abc\r"},
		{name: "newline", token: "ghs_abc\ndef"},
		{name: "leading newline", token: "\nghs_abc"},
		{name: "trailing newline", token: "ghs_abc\n"},
		{name: "crlf", token: "ghs_abc\r\ndef"},
		{name: "nul byte", token: "ghs_abc\x00def"},
		{name: "leading nul byte", token: "\x00ghs_abc"},
		{name: "trailing nul byte", token: "ghs_abc\x00"},
		{name: "only newline", token: "\n"},
		{name: "only nul byte", token: "\x00"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env, err := StepEnvironment(tc.token, forge.RepoRef{Host: "github.com", Owner: "owner", Name: "repo"}, forge.Endpoint{Kind: forge.KindGitHub})
			if err == nil {
				t.Fatalf("expected error for token %q, got env %v", tc.token, env)
			}
			if env != nil {
				t.Errorf("expected nil env on error, got %v", env)
			}
		})
	}
}

// Only a repository ParseRepo gives back unchanged reaches the helper, so
// nothing can break out of its quotes.
func TestStepEnvironmentRejectsInvalidRepositories(t *testing.T) {
	for _, bad := range []forge.RepoRef{
		{},
		{Host: "github.com", Owner: "owner"},
		{Host: "github.com", Owner: "owner", Name: "repo'; id; '"},
		{Host: "github.com", Owner: "..", Name: "repo"},
		{Host: "github.com", Owner: "owner/x", Name: "repo"},
		{Host: "evil.example' x", Owner: "owner", Name: "repo"},
		{Host: "GitHub.com", Owner: "owner", Name: "repo"},
		{Host: "github.com", Owner: "owner", Name: "repo\n"},
	} {
		env, err := StepEnvironment("ghs_valid_token", bad, forge.Endpoint{Kind: forge.KindGitHub})
		if err == nil || env != nil {
			t.Errorf("environment(%+v) = %v, %v", bad, env, err)
		}
	}
}

func runShellHelper(t *testing.T, env []string, helper, action, stdin string) (string, error) {
	t.Helper()
	script := strings.TrimPrefix(helper, "!")
	// Git invokes "!..." helpers as `sh -c '<cmd> "$@"' - <action>`.
	cmd := exec.Command("sh", "-c", script+` "$@"`, "-", action)
	cmd.Dir = t.TempDir()
	cmd.Env = append([]string{"PATH=" + os.Getenv("PATH")}, env...)
	cmd.Stdin = strings.NewReader(stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.String(), err
}

func TestCredentialHelperShellSnippetScoping(t *testing.T) {
	const (
		// Include shell & printf metacharacters to verify quoting and %s formatting.
		token      = `ghs_tok%s$HOME'"\=123`
		repository = "LeonBerner/jidoka"
	)

	env, err := StepEnvironment(token, repo(t, repository), forge.Endpoint{Kind: forge.KindGitHub})
	if err != nil {
		t.Fatalf("StepEnvironment error: %v", err)
	}
	parsed := parseEnv(t, env)
	pairs := parseGitConfig(t, parsed)
	helper := extractCredentialHelper(t, pairs)

	wantOutput := "username=x-access-token\npassword=" + token + "\n"

	allowedCases := []struct {
		name  string
		stdin string
	}{
		{
			name:  "exact repository path",
			stdin: "protocol=https\nhost=github.com\npath=LeonBerner/jidoka\n\n",
		},
		{
			name:  "repository path with .git suffix",
			stdin: "protocol=https\nhost=github.com\npath=LeonBerner/jidoka.git\n\n",
		},
		{
			name:  "ignores unrelated credential fields",
			stdin: "username=ignored\nprotocol=https\nfoo=bar\nhost=github.com\npath=LeonBerner/jidoka\n\n",
		},
	}
	for _, tc := range allowedCases {
		t.Run("allows/"+tc.name, func(t *testing.T) {
			out, err := runShellHelper(t, env, helper, "get", tc.stdin)
			if err != nil {
				t.Fatalf("helper get failed: %v (stdout=%q)", err, out)
			}
			if out != wantOutput {
				t.Errorf("stdout = %q, want %q", out, wantOutput)
			}
		})
	}

	deniedCases := []struct {
		name  string
		stdin string
	}{
		{
			name:  "http protocol",
			stdin: "protocol=http\nhost=github.com\npath=LeonBerner/jidoka\n\n",
		},
		{
			name:  "ssh protocol",
			stdin: "protocol=ssh\nhost=github.com\npath=LeonBerner/jidoka\n\n",
		},
		{
			name:  "missing protocol",
			stdin: "host=github.com\npath=LeonBerner/jidoka\n\n",
		},
		{
			name:  "other host",
			stdin: "protocol=https\nhost=evil.example\npath=LeonBerner/jidoka\n\n",
		},
		{
			name:  "host suffix spoof",
			stdin: "protocol=https\nhost=github.com.evil.example\npath=LeonBerner/jidoka\n\n",
		},
		{
			name:  "subdomain of github.com",
			stdin: "protocol=https\nhost=api.github.com\npath=LeonBerner/jidoka\n\n",
		},
		{
			name:  "uppercase host",
			stdin: "protocol=https\nhost=GITHUB.COM\npath=LeonBerner/jidoka\n\n",
		},
		{
			name:  "missing host",
			stdin: "protocol=https\npath=LeonBerner/jidoka\n\n",
		},
		{
			name:  "different repository same owner",
			stdin: "protocol=https\nhost=github.com\npath=octocat/other\n\n",
		},
		{
			name:  "different owner same repository",
			stdin: "protocol=https\nhost=github.com\npath=attacker/jidoka\n\n",
		},
		{
			name:  "prefix match repository",
			stdin: "protocol=https\nhost=github.com\npath=LeonBerner/jidoka-extra\n\n",
		},
		{
			name:  "subpath under repository",
			stdin: "protocol=https\nhost=github.com\npath=LeonBerner/jidoka/info/refs\n\n",
		},
		{
			name:  "double .git suffix",
			stdin: "protocol=https\nhost=github.com\npath=LeonBerner/jidoka.git.git\n\n",
		},
		{
			name:  "different case repository",
			stdin: "protocol=https\nhost=github.com\npath=LEONBERNER/JIDOKA\n\n",
		},
		{
			name:  "missing path",
			stdin: "protocol=https\nhost=github.com\n\n",
		},
		{
			name:  "empty input",
			stdin: "",
		},
	}
	for _, tc := range deniedCases {
		t.Run("denies/"+tc.name, func(t *testing.T) {
			out, err := runShellHelper(t, env, helper, "get", tc.stdin)
			if err == nil {
				t.Fatalf("expected helper to reject %q, but it exited 0 with stdout=%q", tc.name, out)
			}
			if out != "" {
				t.Errorf("denied helper emitted stdout = %q, want empty", out)
			}
		})
	}

	for _, action := range []string{"store", "erase"} {
		t.Run("ignores/"+action, func(t *testing.T) {
			out, err := runShellHelper(t, env, helper, action, "protocol=https\nhost=evil.example\npath=other/repo\n\n")
			if err != nil {
				t.Fatalf("helper %s failed: %v", action, err)
			}
			if out != "" {
				t.Errorf("helper %s emitted stdout = %q, want empty", action, out)
			}
		})
	}
}

func TestGitCredentialFillResetsGlobalHelpersAndScopesCredentials(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available in PATH")
	}

	const (
		token        = "ghs_scoped_token_98765"
		globalSecret = "leaked-global-secret"
		repository   = "LeonBerner/jidoka"
	)

	env, err := StepEnvironment(token, repo(t, repository), forge.Endpoint{Kind: forge.KindGitHub})
	if err != nil {
		t.Fatalf("StepEnvironment error: %v", err)
	}

	// Poison global Git config with fallback credential helpers for both default
	// and github.com scopes, plus an Authorization extraHeader, to verify that
	// StepEnvironment resets all of them.
	homeDir := t.TempDir()
	globalConfig := filepath.Join(homeDir, "gitconfig")
	poisonedConfig := `[credential]
	helper = !printf 'username=leaked\npassword=` + globalSecret + `\n'
[credential "https://github.com"]
	helper = !printf 'username=leaked\npassword=` + globalSecret + `\n'
[http]
	extraHeader = Authorization: Bearer ` + globalSecret + `
[http "https://github.com/"]
	extraHeader = Authorization: Bearer ` + globalSecret + `
`
	if err := os.WriteFile(globalConfig, []byte(poisonedConfig), 0o600); err != nil {
		t.Fatalf("write global git config: %v", err)
	}

	workDir := t.TempDir()
	runGit := func(stdin string, args ...string) (string, string, error) {
		cmd := exec.Command("git", args...)
		cmd.Dir = workDir
		cmd.Env = append([]string{
			"PATH=" + os.Getenv("PATH"),
			"HOME=" + homeDir,
			"GIT_CONFIG_GLOBAL=" + globalConfig,
			"GIT_CONFIG_NOSYSTEM=1",
		}, env...)
		if stdin != "" {
			cmd.Stdin = strings.NewReader(stdin)
		}
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		err := cmd.Run()
		return stdout.String(), stderr.String(), err
	}

	// Verify matching repository succeeds with and without .git suffix, both via
	// explicit fields and via url= (which requires credential.useHttpPath=true).
	allowedInputs := []struct {
		name  string
		stdin string
	}{
		{
			name:  repository,
			stdin: "protocol=https\nhost=github.com\npath=" + repository + "\n\n",
		},
		{
			name:  repository + ".git",
			stdin: "protocol=https\nhost=github.com\npath=" + repository + ".git\n\n",
		},
		{
			name:  "url " + repository,
			stdin: "url=https://github.com/" + repository + "\n\n",
		},
		{
			name:  "url " + repository + ".git",
			stdin: "url=https://github.com/" + repository + ".git\n\n",
		},
	}
	for _, tc := range allowedInputs {
		t.Run("fill allows "+tc.name, func(t *testing.T) {
			stdout, stderr, err := runGit(tc.stdin, "credential", "fill")
			if err != nil {
				t.Fatalf("git credential fill failed: %v (stderr=%q)", err, stderr)
			}
			if !strings.Contains(stdout, "username=x-access-token\n") {
				t.Errorf("stdout missing expected username: %q", stdout)
			}
			if !strings.Contains(stdout, "password="+token+"\n") {
				t.Errorf("stdout missing expected token: %q", stdout)
			}
			if strings.Contains(stdout, globalSecret) {
				t.Errorf("stdout leaked global credential: %q", stdout)
			}
		})
	}

	// Verify non-matching targets fail and do NOT fall back to the poisoned global helpers.
	deniedTargets := []struct {
		name  string
		stdin string
	}{
		{
			name:  "other repository on github.com",
			stdin: "protocol=https\nhost=github.com\npath=octocat/other-repo\n\n",
		},
		{
			name:  "other host",
			stdin: "protocol=https\nhost=example.com\npath=LeonBerner/jidoka\n\n",
		},
		{
			name:  "insecure http protocol",
			stdin: "protocol=http\nhost=github.com\npath=LeonBerner/jidoka\n\n",
		},
	}
	for _, tc := range deniedTargets {
		t.Run("fill denies "+tc.name, func(t *testing.T) {
			stdout, _, err := runGit(tc.stdin, "credential", "fill")
			if err == nil {
				t.Fatalf("expected git credential fill to fail for %s, got stdout=%q", tc.name, stdout)
			}
			if strings.Contains(stdout, token) {
				t.Errorf("stdout leaked scoped token: %q", stdout)
			}
			if strings.Contains(stdout, globalSecret) {
				t.Errorf("stdout fell back to global credential helper: %q", stdout)
			}
		})
	}

	stdout, stderr, err := runGit("", "config", "--get-all", "url.https://github.com/.insteadOf")
	if err != nil {
		t.Fatalf("git config url insteadOf failed: %v (stderr=%q)", err, stderr)
	}
	lines := strings.Split(strings.TrimSpace(stdout), "\n")
	wantInsteadOf := []string{"git@github.com:", "ssh://git@github.com/"}
	if !slices.Equal(lines, wantInsteadOf) {
		t.Errorf("url.https://github.com/.insteadOf = %v, want %v", lines, wantInsteadOf)
	}
}

// Each repository a step may read has its own token, and the helper gives it for
// no other path, on the same host or another.
func TestTheHelperGivesEachRepositoryItsOwnToken(t *testing.T) {
	home, shared := repo(t, "LeonBerner/home"), repo(t, "git.example.test/acme/shared")
	env, err := StepEnvironment("job-token", repo(t, "LeonBerner/jidoka"), forge.Endpoint{Kind: forge.KindGitHub}, Readable{Repo: home, Token: "home-token"}, Readable{Repo: shared, Token: "shared-token"})
	if err != nil {
		t.Fatal(err)
	}
	parsed := parseEnv(t, env)
	if parsed["GH_TOKEN"] != "job-token" || parsed[ReadTokenVariable(0)] != "home-token" || parsed[ReadTokenVariable(1)] != "shared-token" {
		t.Fatalf("environment = %q", env)
	}
	for name := range parsed {
		if strings.HasSuffix(parsed[name], "-token") != HoldsToken(name) {
			t.Errorf("HoldsToken(%s) = %v", name, HoldsToken(name))
		}
	}
	for path, want := range map[string]string{
		"github.com/LeonBerner/jidoka":       "job-token",
		"github.com/LeonBerner/home":         "home-token",
		"github.com/LeonBerner/home.git":     "home-token",
		"git.example.test/acme/shared.git":   "shared-token",
		"github.com/LeonBerner/homes":        "",
		"github.com/LeonBerner/other":        "",
		"github.com/acme/shared":             "",
		"git.example.test/LeonBerner/home":   "",
		"git.example.test/LeonBerner/jidoka": "",
	} {
		host, name, _ := strings.Cut(path, "/")
		fill := exec.Command("git", "credential", "fill")
		fill.Env = append([]string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS="}, env...)
		fill.Stdin = strings.NewReader("protocol=https\nhost=" + host + "\npath=" + name + "\n\n")
		output, err := fill.Output()
		_, password, _ := strings.Cut(string(output), "password=")
		if password = strings.TrimSpace(password); password != want || (want == "") != (err != nil) {
			t.Errorf("git got %q for %s (%v), want %q", password, path, err, want)
		}
	}
}

func TestAnAgentSendsTheTokenThatOnlyReads(t *testing.T) {
	env, err := StepEnvironment("write-token", repo(t, "LeonBerner/jidoka"), forge.Endpoint{Kind: forge.KindGitHub})
	if err != nil {
		t.Fatal(err)
	}
	if same := ForAgent(env); !slices.Equal(same, env) {
		t.Fatalf("without an agent token, ForAgent changed the environment to %q", same)
	}
	agent, err := AgentEnvironment("read-token")
	if err != nil {
		t.Fatal(err)
	}
	swapped := parseEnv(t, ForAgent(append(env, agent...)))
	if _, ok := swapped[AgentTokenEnv]; ok {
		t.Errorf("an agent still has %s", AgentTokenEnv)
	}
	for _, name := range TokenVariables {
		if swapped[name] != "read-token" {
			t.Errorf("%s = %q, want the token that only reads", name, swapped[name])
		}
	}
	if !HoldsToken(AgentTokenEnv) {
		t.Errorf("HoldsToken(%s) = false", AgentTokenEnv)
	}
	fill := exec.Command("git", "credential", "fill")
	fill.Env = append([]string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS="}, ForAgent(append(env, agent...))...)
	fill.Stdin = strings.NewReader("protocol=https\nhost=github.com\npath=LeonBerner/jidoka.git\n\n")
	output, err := fill.Output()
	if err != nil || !strings.Contains(string(output), "password=read-token\n") {
		t.Fatalf("git sent %q (%v), want the token that only reads", output, err)
	}
	if empty, err := AgentEnvironment(""); err != nil || empty != nil {
		t.Errorf("AgentEnvironment(\"\") = %q, %v", empty, err)
	}
	if _, err := AgentEnvironment("two\nlines"); err == nil {
		t.Error("AgentEnvironment took a token on two lines")
	}
}
