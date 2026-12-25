package agentrunner

import (
	"slices"
	"strings"
	"testing"
)

const sandboxOn = "sandbox:\n  enabled: true\n"

func TestSettingsReadLoginAsABoolOrABlock(t *testing.T) {
	onHost(t, "darwin")
	for _, test := range []struct {
		body string
		want Login
	}{
		{"", Login{}},
		{"login: false\n", Login{}},
		{"login: true\n", Login{Enabled: true}},
		{"login: {}\n", Login{Enabled: true}},
		{"login: true\n" + sandboxOn, Login{Enabled: true}},
		{"login:\n  copy: [.claude/skills, ./.claude/CLAUDE.md, .claude/skills]\n" + sandboxOn, Login{Enabled: true, Copy: []string{".claude/skills", ".claude/CLAUDE.md"}}},
	} {
		runner, _, err := completeBody(t, runnerBase+test.body)
		if err != nil || runner.Login.Enabled != test.want.Enabled || !slices.Equal(runner.Login.Copy, test.want.Copy) {
			t.Fatalf("%q: login = %+v, err = %v, want %+v", test.body, runner.Login, err, test.want)
		}
	}
}

func TestSettingsRejectABadLogin(t *testing.T) {
	onHost(t, "darwin")
	for _, test := range []struct{ body, want string }{
		{"login:\n  copyy: [a]\n", "unknown key copyy on line 4"},
		{"login: maybe\n", "line 3: cannot unmarshal !!str `maybe` into bool"},
		{"login:\n  copy: [/etc/passwd]\n" + sandboxOn, `login.copy: "/etc/passwd" must name a path below your home directory`},
		{"login:\n  copy: [../.ssh]\n" + sandboxOn, "login.copy"},
		{"login:\n  copy: [.]\n" + sandboxOn, "login.copy"},
		{"login:\n  copy: [\"\"]\n" + sandboxOn, "login.copy"},
		{"login:\n  copy: [\"  \"]\n" + sandboxOn, "login.copy"},
		{"login:\n  copy: [\"./ \"]\n" + sandboxOn, `login.copy: "./ " must name a path below your home directory`},
	} {
		if _, _, err := completeBody(t, runnerBase+test.body); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Fatalf("%q: error = %v, want %q", test.body, err, test.want)
		}
	}
}

func TestSettingsRejectLoginCopyWithoutTheSandbox(t *testing.T) {
	for _, host := range []string{"darwin", "linux"} {
		onHost(t, host)
		_, _, err := completeBody(t, runnerBase+"login:\n  copy: [.claude/skills]\n")
		if err == nil || !strings.Contains(err.Error(), "login.copy: only a sandboxed run has a private home to copy into") {
			t.Fatalf("%s: error = %v", host, err)
		}
	}
}
