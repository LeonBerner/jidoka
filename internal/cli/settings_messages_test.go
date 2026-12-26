package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/LeonBerner/tsune/internal/config"
)

type wrongFile struct {
	body    string
	message string
	env     map[string]string
}

func TestEachCommandSaysWhatIsWrongInItsFileOfSettings(t *testing.T) {
	for _, entry := range os.Environ() {
		if name, _, _ := strings.Cut(entry, "="); strings.HasPrefix(name, "TSUNE_") || name == "NOTIFY_WEBHOOK_URL" {
			t.Setenv(name, "")
		}
	}
	t.Setenv(config.ListenEnv, "127.0.0.1:0")
	t.Setenv("FORGEJO_TOKEN", "token")
	for _, kind := range []struct {
		file    string
		command []string
		wrong   []wrongFile
	}{
		{"config.yaml", []string{"start"}, wrongConfigs},
		{"runner.yaml", []string{"runner", "start"}, wrongRunners},
	} {
		for _, test := range append(kind.wrong, wrongFile{"#" + strings.Repeat(" ", 1<<20), `read config "FILE": file exceeds 1048576 bytes`, nil}) {
			t.Run(kind.file+"/"+test.message, func(t *testing.T) {
				for variable, value := range test.env {
					t.Setenv(variable, value)
				}
				path := writeConfigFile(t, t.TempDir(), kind.file, test.body)
				refuses(t, append(kind.command, "--config", path), strings.ReplaceAll(test.message, "FILE", path))
			})
		}
		missing := filepath.Join(t.TempDir(), kind.file)
		refuses(t, append(kind.command, "--config", missing), `read config "`+missing+`": open `+missing+": no such file or directory")
		inTempDirectory(t)
		directory, err := os.Getwd()
		if err != nil {
			t.Fatal(err)
		}
		refuses(t, kind.command, "no "+kind.file+" in "+directory+". Run Tsune from the directory that holds its configuration, create one there with tsune init, or pass --config")
	}
}

func refuses(t *testing.T, command []string, message string) {
	t.Helper()
	var stderr bytes.Buffer
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	exitCode := Execute(ctx, command, strings.NewReader(""), &bytes.Buffer{}, &stderr, "test")
	if want := "tsune: " + message + "\n"; exitCode != 2 || stderr.String() != want {
		t.Errorf("tsune %s exits with %d and says\n%swant 2 and\n%s", strings.Join(command, " "), exitCode, stderr.String(), want)
	}
}

const (
	aForge  = "forges:\n  - host: git.example.com\n    kind: forgejo\n    handle: tsune\n    token_env: FORGEJO_TOKEN\n    repositories: [team/app]\n"
	aGitHub = "github:\n  repositories: [owner/one, owner/two]\n"
	aRunner = "control_plane: http://10.0.0.5:7331\ntoken_file: runner.token\n"
)

var wrongConfigs = []wrongFile{
	{"server: x\n", "parse config \"FILE\": line 1: cannot unmarshal !!str `x`", nil},
	{"auth: x\n", "parse config \"FILE\": line 1: cannot unmarshal !!str `x`", nil},
	{"github: x\n", "parse config \"FILE\": line 1: cannot unmarshal !!str `x`", nil},
	{"linear: x\n", "parse config \"FILE\": line 1: cannot unmarshal !!str `x`", nil},
	{"notify: x\n", "parse config \"FILE\": line 1: cannot unmarshal !!str `x`", nil},
	{"telemetry: x\n", "parse config \"FILE\": line 1: cannot unmarshal !!str `x`", nil},
	{"github_issues: x\n", "parse config \"FILE\": line 1: cannot unmarshal !!str `x`", nil},
	{"forges: x\n", "parse config \"FILE\": line 1: cannot unmarshal !!str `x` into a list", nil},
	{"forges: [x]\n", "parse config \"FILE\": line 1: cannot unmarshal !!str `x`", nil},
	{"projects: [x]\n", `parse config "FILE": line 1: cannot unmarshal !!seq into a mapping`, nil},
	{"projects: {owner/one: 3}\n", "parse config \"FILE\": line 1: cannot unmarshal !!int `3`", nil},
	{"projects: {owner/one: {daily_budget: 3}}\n", "parse config \"FILE\": line 1: cannot unmarshal !!int `3`", nil},
	{"projects: {owner/one: {home: [owner/two]}}\n", `parse config "FILE": line 1: cannot unmarshal !!seq into string`, nil},
	{"auth: {github: true}\n", "parse config \"FILE\": line 1: cannot unmarshal !!bool `true`", nil},
	{"auth: {proxy: x}\n", "parse config \"FILE\": line 1: cannot unmarshal !!str `x`", nil},
	{"auth: {proxy: {match: [email]}}\n", `parse config "FILE": line 1: cannot unmarshal !!seq`, nil},
	{"github: {app: 3}\n", "parse config \"FILE\": line 1: cannot unmarshal !!int `3`", nil},
	{"github: {app: {id: 1, private_key_command: op read key}}\n", "parse config \"FILE\": line 1: cannot unmarshal !!str `op read...` into []string", nil},
	{"- server\n", `parse config "FILE": line 1: cannot unmarshal !!seq`, nil},
	{"server: {retention_days: x}\n", "parse config \"FILE\": line 1: cannot unmarshal !!str `x` into int", nil},
	{"server: {run_timeout: [1]}\n", `parse config "FILE": line 1: cannot unmarshal !!seq into string`, nil},
	{"linear: {projects: x}\n", "parse config \"FILE\": line 1: cannot unmarshal !!str `x` into map[string]string", nil},
	{aForge + "    issues: x\n", "parse config \"FILE\": line 7: cannot unmarshal !!str `x`", nil},
	{"server: x\nauth: true\n", "parse config \"FILE\": line 1: cannot unmarshal !!str `x`; line 2: cannot unmarshal !!bool `true`", nil},
	{"server: [", `parse config "FILE": yaml: line 1: did not find expected node content`, nil},
	{"github: {handle: one}\n---\ngithub: {handle: two}\n", `parse config "FILE": only one YAML document is allowed`, nil},
	{"server: {state: factory}\n", `parse config "FILE": unknown key state on line 1`, nil},
	{"server: {token: a, state: b}\nx: 1\n", `parse config "FILE": unknown key token on line 1; unknown key state on line 1; unknown key x on line 2`, nil},
	{"github: {app: {id: 1, private_key: secret}}\n", `parse config "FILE": unknown key private_key on line 1`, nil},
	{"linear:\n  app_user_id: app\n  teams: {ENG: owner/one}\n  token: secret\n", `parse config "FILE": unknown key token on line 4`, nil},
	{"linear:\n  app_user_id: app\n  teams: {ENG: owner/one}\n  client_secret: secret\n", `parse config "FILE": unknown key client_secret on line 4`, nil},
	{"auth: {proxy: {header: X-Email, secret: s}}\n", `parse config "FILE": unknown key secret on line 1`, nil},
	{aForge + "    token: secret\n", `parse config "FILE": unknown key token on line 7`, nil},
	{"telemetry: {metrics_listen: 127.0.0.1:9464, metrics_token: secret}\n", `parse config "FILE": unknown key metrics_token on line 1`, nil},
	{aGitHub + "github_issues: {token: secret}\n", `parse config "FILE": unknown key token on line 3`, nil},
	{"auth: {github: {client_secret: secret}}\n", `parse config "FILE": unknown key client_secret on line 1`, nil},
	{"server: {run_timeout: \"soon\"}\n", `server.run_timeout must be a duration of 1s or more, such as 30m, not "soon"`, nil},
	{"server: {run_timeout: \"-1m\"}\n", `server.run_timeout must be a duration of 1s or more, such as 30m, not "-1m"`, nil},
	{"server: {run_timeout: \"999ms\"}\n", `server.run_timeout must be a duration of 1s or more, such as 30m, not "999ms"`, nil},
	{"server: {queue_timeout: \"0s\"}\n", `server.queue_timeout must be a duration of 1s or more, such as 30m, not "0s"`, nil},
	{"server: {queue_timeout: \"500us\"}\n", `server.queue_timeout must be a duration of 1s or more, such as 30m, not "500us"`, nil},
	{"server: {retention_days: 0}\n", "server.retention_days must be between 1 and 3650", nil},
	{"server: {retention_days: 3651}\n", "server.retention_days must be between 1 and 3650", nil},
	{"server: {output_retention_days: 0}\n", "server.output_retention_days must be between 1 and 3650", nil},
	{"server: {output_retention_days: 3651}\n", "server.output_retention_days must be between 1 and 3650", nil},
	{"server: {checkpoint_retention_days: -1}\n", "server.checkpoint_retention_days must be between 1 and 3650", nil},
	{"server: {checkpoint_retention_days: 3651}\n", "server.checkpoint_retention_days must be between 1 and 3650", nil},
	{"server: {tls_cert: tls.crt}\n", "tls_cert and tls_key must be set together", nil},
	{"server: {tls_key: tls.key}\n", "tls_cert and tls_key must be set together", nil},
	{"server: {public_url: \"tsune.example.com\"}\n", "server.public_url must be an http or https URL with no user name or password", nil},
	{"server: {public_url: \"ftp://tsune.example.com\"}\n", "server.public_url must be an http or https URL with no user name or password", nil},
	{"server: {public_url: \"https://a:b@tsune.example.com\"}\n", "server.public_url must be an http or https URL with no user name or password", nil},
	{"server: {trusted_proxies: x}\n", `parse config "FILE": server.trusted_proxies on line 1 must be a list of addresses and CIDRs`, nil},
	{"server: {trusted_proxies: [a.example.com]}\n", `parse config "FILE": server.trusted_proxies: "a.example.com" is not an address or a CIDR`, nil},
	{"server: {trusted_proxies: [0.0.0.0/0]}\n", `parse config "FILE": server.trusted_proxies: 0.0.0.0/0 is wider than a /16 of public addresses, so anyone in it could name any address; list the addresses your proxies connect from`, nil},
	{"server: {trusted_proxies: [\"::/0\"]}\n", `parse config "FILE": server.trusted_proxies: ::/0 is wider than the IPv4 addresses written as IPv6; write IPv4 ranges as IPv4`, nil},
	{"server: {trusted_proxies: [10.0.0.1, 8.0.0.0/8]}\n", `parse config "FILE": server.trusted_proxies: 8.0.0.0/8 is wider than a /16 of public addresses, so anyone in it could name any address; list the addresses your proxies connect from`, nil},
	{"server: {trusted_proxies: [\"::ffff:0:0/95\"]}\n", `parse config "FILE": server.trusted_proxies: ::ffff:0:0/95 is wider than the IPv4 addresses written as IPv6; write IPv4 ranges as IPv4`, nil},
	{"server: {trusted_proxies: [\"64:ff9b::/96\"]}\n", `parse config "FILE": server.trusted_proxies: 64:ff9b::/96 is wider than a /16 of public addresses, so anyone in it could name any address; list the addresses your proxies connect from`, nil},
	{"auth: {bootstrap_admin: octocat}\n", `auth.bootstrap_admin must be "github-id:<your GitHub user ID>"; "gh api users/<login> --jq .id" prints the ID`, nil},
	{"auth: {bootstrap_admin: github:octocat}\n", `auth.bootstrap_admin must be "github-id:<your GitHub user ID>"; "gh api users/<login> --jq .id" prints the ID`, nil},
	{"auth: {bootstrap_admin: github-id:octocat}\n", `auth.bootstrap_admin must be "github-id:<your GitHub user ID>"; "gh api users/<login> --jq .id" prints the ID`, nil},
	{"auth: {bootstrap_admin: \"github-id:\"}\n", `auth.bootstrap_admin must be "github-id:<your GitHub user ID>"; "gh api users/<login> --jq .id" prints the ID`, nil},
	{"auth: {proxy: {header: X-Email, match: login}}\n", `auth.proxy.match must be github-id or email, not "login"`, nil},
	{"auth: {proxy: {header: X-Email}}\n", "auth.proxy.header needs auth.proxy.match or TSUNE_PROXY_MATCH: github-id when the header holds the person's GitHub user ID, email when it holds their email", nil},
	{"auth: {proxy: {header: X-Forwarded-User, match: github-id}}\n", "auth.proxy.match: X-Forwarded-User holds a login at the common proxies, and a person who renames their GitHub login to another member's user ID would sign in as them; use email with the header that holds the email", nil},
	{"auth: {proxy: {match: email}}\n", "auth.proxy.match needs auth.proxy.header, the header the proxy names the person in", nil},
	{"auth: {proxy: {header: \"X Email\"}}\n", `auth.proxy.header: "X Email" is not a header name`, nil},
	{"auth: {proxy: {header: authorization, match: email}}\n", "auth.proxy.header: Tsune reads Authorization for something else; name the header the proxy puts the person in", nil},
	{"{}\n", "TSUNE_PUBLIC_URL must be an http or https URL with no user name or password", map[string]string{"TSUNE_PUBLIC_URL": "ftp://tsune.example.net"}},
	{"{}\n", "TSUNE_TRUSTED_PROXIES: 0.0.0.0/1 is wider than a /16 of public addresses, so anyone in it could name any address; list the addresses your proxies connect from", map[string]string{"TSUNE_TRUSTED_PROXIES": "0.0.0.0/1"}},
	{"{}\n", `TSUNE_TRUSTED_PROXIES: "" is not an address or a CIDR`, map[string]string{"TSUNE_TRUSTED_PROXIES": "10.0.0.1,,10.0.0.2"}},
	{"{}\n", `TSUNE_ALLOW_TOKEN_ONLY_PUBLIC must be true or false, not "yes please"`, map[string]string{"TSUNE_ALLOW_TOKEN_ONLY_PUBLIC": "yes please"}},
	{"{}\n", `TSUNE_GITHUB_SIGNIN must be true or false, not "on"`, map[string]string{"TSUNE_GITHUB_SIGNIN": "on"}},
	{"{}\n", `auth.bootstrap_admin must be "github-id:<your GitHub user ID>"; "gh api users/<login> --jq .id" prints the ID`, map[string]string{"TSUNE_BOOTSTRAP_ADMIN": "octocat"}},
	{"{}\n", "TSUNE_PROXY_HEADER needs auth.proxy.match or TSUNE_PROXY_MATCH: github-id when the header holds the person's GitHub user ID, email when it holds their email", map[string]string{"TSUNE_PROXY_HEADER": "X-Email"}},
	{"{}\n", "TSUNE_PROXY_MATCH needs auth.proxy.header, the header the proxy names the person in", map[string]string{"TSUNE_PROXY_MATCH": "email"}},
	{"{}\n", "TSUNE_PROXY_HEADER: Tsune reads Cookie for something else; name the header the proxy puts the person in", map[string]string{"TSUNE_PROXY_HEADER": "Cookie"}},
	{"{}\n", `TSUNE_PROXY_MATCH must be github-id or email, not "Email"`, map[string]string{"TSUNE_PROXY_HEADER": "X-Email", "TSUNE_PROXY_MATCH": "Email"}},
	{"{}\n", "TSUNE_PROXY_MATCH: Remote-User holds a login at the common proxies, and a person who renames their GitHub login to another member's user ID would sign in as them; use email with the header that holds the email", map[string]string{"TSUNE_PROXY_HEADER": "Remote-User", "TSUNE_PROXY_MATCH": "github-id"}},
	{"{}\n", "notify.webhook must be an http or https URL with no user name or password", map[string]string{"NOTIFY_WEBHOOK_URL": "hooks.example.com"}},
	{"github: {steward_retries: -1}\n", "github.steward_retries must be between 0 and 5", nil},
	{"github: {steward_retries: 6}\n", "github.steward_retries must be between 0 and 5", nil},
	{"github: {review_bots: [\"*\"]}\n", `github.review_bots: "*" is not a login; list each bot by its own`, nil},
	{"github: {handle: bot, review_bots: [lint, Bot]}\n", "github.review_bots: Bot is Tsune's own account, whose comments never count", nil},
	{"github: {app: {private_key_file: app.pem}}\n", "github.app.id is required: the App ID from the app's settings page", nil},
	{"github: {app: {id: 1}}\n", "github.app.private_key_file or github.app.private_key_command is required: the path to the app's private key, or a command that prints it", nil},
	{"github: {app: {id: 1, private_key_command: [\"\", read]}}\n", "github.app.private_key_command must start with the name of a program", nil},
	{"github: {app: {id: 1, private_key_file: app.pem, private_key_command: [op]}}\n", "github.app.private_key_file and github.app.private_key_command cannot both be set", nil},
	{"forges:\n  - host: \"\"\n    kind: forgejo\n    handle: tsune\n    token_env: FORGEJO_TOKEN\n    repositories: [team/app]\n", "forges[0].host is required", nil},
	{"forges:\n  - host: not a host\n    kind: forgejo\n    handle: tsune\n    token_env: FORGEJO_TOKEN\n    repositories: [team/app]\n", `forges[0].host "not a host" is not a host name`, nil},
	{"forges:\n  - host: github.com\n    kind: forgejo\n    handle: tsune\n    token_env: FORGEJO_TOKEN\n    repositories: [team/app]\n", "forges[0].host github.com is the github section's forge; list its repositories in github.repositories", nil},
	{"forges:\n  - host: git.example.com\n    kind: \"\"\n    handle: tsune\n    token_env: FORGEJO_TOKEN\n    repositories: [team/app]\n", `forges[0].kind must be "forgejo"`, nil},
	{"forges:\n  - host: git.example.com\n    kind: gitlab\n    handle: tsune\n    token_env: FORGEJO_TOKEN\n    repositories: [team/app]\n", `forges[0].kind must be "forgejo", not "gitlab"`, nil},
	{"forges:\n  - host: git.example.com\n    kind: forgejo\n    handle: \"\"\n    token_env: FORGEJO_TOKEN\n    repositories: [team/app]\n", "forges[0].handle is required: the bot account's login", nil},
	{"forges:\n  - host: git.example.com\n    kind: forgejo\n    handle: tsune\n    token_env: FORGEJO_TOKEN\n    repositories: [app]\n", `forges[0].repositories: "app" is not a repository like owner/name`, nil},
	{"forges:\n  - host: git.example.com\n    kind: forgejo\n    handle: tsune\n    token_env: FORGEJO_TOKEN\n    repositories: [other.example.com/team/app]\n", `forges[0].repositories: "other.example.com/team/app" is not on git.example.com`, nil},
	{"forges:\n  - host: git.example.com\n    kind: forgejo\n    handle: tsune\n    token_env: FORGEJO_TOKEN\n    repositories: [team/app, Team/App]\n", "forges[0].repositories lists git.example.com/Team/App twice", nil},
	{"forges:\n  - host: git.example.com\n    kind: forgejo\n    handle: tsune\n    token_env: \"\"\n    repositories: [team/app]\n", "forges[0].token_env is required: the environment variable that holds the bot's access token", nil},
	{"forges:\n  - host: git.example.com\n    kind: forgejo\n    handle: tsune\n    token_env: UNSET_TOKEN\n    repositories: [team/app]\n", "forges[0]: set UNSET_TOKEN to the bot's access token for git.example.com", nil},
	{aForge + "    api_url: ftp://git.example.com\n", "forges[0].api_url must be an http or https URL with no user name or password", nil},
	{aForge + "    review_bots: [\"*\"]\n", `forges[0].review_bots: "*" is not a login; list each bot by its own`, nil},
	{aForge + "  - host: git.example.com\n    kind: forgejo\n    handle: tsune\n    token_env: FORGEJO_TOKEN\n    repositories: [team/app]\n", "forges[1].host git.example.com is already forges[0]", nil},
	{aForge + "    issues: {in_progress_label: Tsune}\n", "forges[0].issues.in_progress_label must differ from label", nil},
	{aForge + "    issues: {poll_seconds: 5}\n", "forges[0].issues.poll_seconds must be at least 10", nil},
	{aForge + "    issues: {max_jobs_per_hour: -1}\n", "forges[0].issues.max_jobs_per_hour must be positive", nil},
	{aForge + "    issues: {repositories: [team/other]}\n", "forges[0].issues.repositories: team/other must also be listed in the forge's repositories", nil},
	{"forges:\n  - host: git.example.com\n    kind: forgejo\n    handle: tsune\n    token_env: FORGEJO_TOKEN\n    repositories: []\n    issues: {}\n", "forges[0].issues: list the forge's repositories, whose issues Tsune watches", nil},
	{aGitHub + "projects: {owner/other: {}}\n", "projects: owner/other is not in github.repositories or a forge's repositories. A project added in the web app has its settings in Settings", nil},
	{aGitHub + "projects: {owner/one: {max_running_jobs: 0}}\n", "projects: owner/one.max_running_jobs must be at least 1. Leave it out for no cap", nil},
	{aGitHub + "projects: {owner/one: {}, OWNER/ONE: {}}\n", "projects names owner/one twice", nil},
	{aGitHub + "projects: {owner: {}}\n", `projects: "owner" is not a repository like owner/name`, nil},
	{aGitHub + "projects: {owner/one: {daily_budget: {}}}\n", "projects: owner/one.daily_budget: give tokens, usd or both, or leave it out", nil},
	{aGitHub + "projects: {owner/one: {daily_budget: {usd: -1}}}\n", "projects: owner/one.daily_budget: usd must be a number of dollars from 0 up, not -1", nil},
	{aGitHub + "projects: {owner/one: {home: owner/other}}\n", "projects: owner/one.home: owner/other is not in github.repositories or a forge's repositories. List it there, even when it was added in the web app", nil},
	{aGitHub + "projects: {owner/one: {home: owner}}\n", `projects: owner/one.home: "owner" is not a repository like owner/name`, nil},
	{aGitHub + "projects: {owner/one: {home: Owner/One}}\n", "projects: owner/one cannot be its own home repository", nil},
	{aGitHub + "projects: {owner/one: {home: owner/two}, owner/two: {home: owner/one}}\n", "projects: the home repository of owner/one, owner/two, has a home repository itself, owner/one. A home repository cannot have one", nil},
	{aGitHub + "projects: {owner/one: {max_running_jobs: 0, daily_budget: {}, home: owner}}\n", "projects: owner/one.max_running_jobs must be at least 1. Leave it out for no cap", nil},
	{aGitHub + "github_issues: {allowed_apps: [dependabot]}\n", `github_issues: allowed_apps lists "dependabot", which is not the account ID of one app; "gh api 'users/<app>[bot]' --jq .id" prints one`, nil},
	{aGitHub + "github_issues: {poll_seconds: 5}\n", "github_issues: poll_seconds must be at least 10", nil},
	{aGitHub + "github_issues: {poll_seconds: -1}\n", "github_issues: poll_seconds must be at least 10", nil},
	{aGitHub + "github_issues: {max_jobs_per_hour: -1}\n", "github_issues: max_jobs_per_hour must be positive", nil},
	{aGitHub + "github_issues: {repositories: [owner/other]}\n", "github_issues.repositories: owner/other must also be listed in github.repositories", nil},
	{aGitHub + "github_issues: {repositories: [other]}\n", `github_issues.repositories: invalid repository "other"`, nil},
	{aGitHub + "github_issues: {in_progress_label: Tsune}\n", "github_issues: in_progress_label must differ from label", nil},
	{"github_issues: {}\n", "github_issues: set at least one repository in github.repositories", nil},
	{"linear: {app_user_id: app}\n", "linear: set projects or teams to take work from Linear, or remove the linear section", nil},
	{"linear:\n  app_user_id: app\n  teams: {ENG: owner/one}\n", "linear: list the Linear user IDs allowed to assign work in allowed_users", nil},
	{"linear: {allowed_users: [a], teams: {ENG: owner/one}}\n", "linear: set app_user_id to the Tsune app's Linear user, so only issues assigned to it start jobs", nil},
	{"linear:\n  app_user_id: app\n  teams: {ENG: owner/one}\n  allowed_users: [a]\n  poll_interval: 1s\n", "linear: poll_interval must be a duration of at least 10s, such as 60s", nil},
	{"linear:\n  app_user_id: app\n  teams: {ENG: owner/one}\n  allowed_users: [a]\n  max_jobs_per_hour: -1\n", "linear: max_jobs_per_hour must be positive", nil},
	{"linear:\n  app_user_id: app\n  teams: {ENG: owner/one}\n  allowed_users: [a]\n  projects: {Airtime: \"\"}\n", "linear: each project needs a name or ID and a repository", nil},
	{"linear: {app_user_id: app, allowed_users: [a], teams: {ENG: \"\"}}\n", "linear: each team needs a key and a repository", nil},
	{"notify: {webhook: hooks.example.com}\n", "notify.webhook must be an http or https URL with no user name or password", nil},
	{"telemetry: {otlp_endpoint: \"localhost:4318\"}\n", "telemetry.otlp_endpoint must be an http or https URL with no user name or password, such as http://localhost:4318", nil},
	{"telemetry: {metrics_listen: \"9464\"}\n", "telemetry.metrics_listen must be a host and port, such as 127.0.0.1:9464", nil},
	{"server: {listen: \"127.0.0.1:0\"}\ntelemetry: {metrics_listen: \"127.0.0.1:0\"}\n", "telemetry.metrics_listen must differ from server.listen: metrics get a listener of their own", nil},
	{"server: {run_timeout: soon, public_url: x}\nauth: {bootstrap_admin: x}\n", "server.public_url must be an http or https URL with no user name or password", nil},
	{"auth: {bootstrap_admin: x}\ngithub: {steward_retries: 9}\n", `auth.bootstrap_admin must be "github-id:<your GitHub user ID>"; "gh api users/<login> --jq .id" prints the ID`, nil},
	{"github: {steward_retries: 9}\nforges:\n  - host: git.example.com\n    kind: x\n    handle: tsune\n    token_env: FORGEJO_TOKEN\n    repositories: [team/app]\n", "github.steward_retries must be between 0 and 5", nil},
	{"forges:\n  - host: git.example.com\n    kind: x\n    handle: tsune\n    token_env: FORGEJO_TOKEN\n    repositories: [team/app]\nprojects: {owner: {}}\n", `forges[0].kind must be "forgejo", not "x"`, nil},
	{aGitHub + "projects: {owner: {}}\ngithub_issues: {poll_seconds: 5}\n", `projects: "owner" is not a repository like owner/name`, nil},
	{aGitHub + "github_issues: {poll_seconds: 5}\nlinear: {app_user_id: app}\n", "github_issues: poll_seconds must be at least 10", nil},
	{"linear: {app_user_id: app}\nnotify: {webhook: x}\n", "linear: set projects or teams to take work from Linear, or remove the linear section", nil},
	{"notify: {webhook: x}\ntelemetry: {otlp_endpoint: x}\n", "notify.webhook must be an http or https URL with no user name or password", nil},
}

var wrongRunners = []wrongFile{
	{"- a\n", `parse config "FILE": line 1: cannot unmarshal !!seq`, nil},
	{"docker: yes\n", "parse config \"FILE\": line 1: cannot unmarshal !!str `yes`", nil},
	{"docker: {cpus: a}\n", "parse config \"FILE\": line 1: cannot unmarshal !!str `a` into float64", nil},
	{"docker: {env: A}\n", "parse config \"FILE\": line 1: cannot unmarshal !!str `A` into []string", nil},
	{"kubernetes: [a]\n", `parse config "FILE": line 1: cannot unmarshal !!seq`, nil},
	{"kubernetes: {context: [a]}\n", `parse config "FILE": line 1: cannot unmarshal !!seq into string`, nil},
	{"credentials: X\n", "parse config \"FILE\": line 1: cannot unmarshal !!str `X` into a list", nil},
	{"credentials: [X]\n", "parse config \"FILE\": line 1: cannot unmarshal !!str `X`", nil},
	{"sandbox: true\n", "parse config \"FILE\": line 1: cannot unmarshal !!bool `true`", nil},
	{"sandbox: {read: a}\n", "parse config \"FILE\": line 1: cannot unmarshal !!str `a` into []string", nil},
	{"login: 3\n", "parse config \"FILE\": line 1: cannot unmarshal !!int `3` into bool", nil},
	{"login: [a]\n", `parse config "FILE": line 1: cannot unmarshal !!seq into bool`, nil},
	{"login: {copy: a}\n", "parse config \"FILE\": line 1: cannot unmarshal !!str `a` into []string", nil},
	{"login: {copyy: a}\n", `parse config "FILE": unknown key copyy on line 1`, nil},
	{"slots: a\n", "parse config \"FILE\": line 1: cannot unmarshal !!str `a` into int", nil},
	{"env: A\n", "parse config \"FILE\": line 1: cannot unmarshal !!str `A` into []string", nil},
	{"labels: a\n", "parse config \"FILE\": line 1: cannot unmarshal !!str `a` into []string", nil},
	{"docker: yes\nsandbox: true\n", "parse config \"FILE\": line 1: cannot unmarshal !!str `yes`; line 2: cannot unmarshal !!bool `true`", nil},
	{"control_plane: [", `parse config "FILE": yaml: line 1: did not find expected node content`, nil},
	{"slots: 1\n---\nslots: 2\n", `parse config "FILE": only one YAML document is allowed`, nil},
	{"name: worker\ntoken: secret\n", `parse config "FILE": unknown key name on line 1; unknown key token on line 2`, nil},
	{"{}\n", "control_plane must be an http or https URL with no user name or password", nil},
	{"control_plane: 10.0.0.5:7331\n", "control_plane must be an http or https URL with no user name or password", nil},
	{"control_plane: ftp://10.0.0.5\n", "control_plane must be an http or https URL with no user name or password", nil},
	{"control_plane: http://a:b@10.0.0.5\n", "control_plane must be an http or https URL with no user name or password", nil},
	{aRunner + "slots: -1\n", "slots must be positive", nil},
	{aRunner + "env: [BAD=NAME]\n", `env: invalid environment variable name "BAD=NAME"`, nil},
	{aRunner + "env: [A_KEY, TSUNE_PROXY_SECRET]\n", "TSUNE_PROXY_SECRET proves a request came through the proxy in front of the control plane, so a step that held it could sign in as any member; remove it from env and docker.env", nil},
	{aRunner + "docker: {image: img, env: [TSUNE_PROXY_SECRET]}\n", "TSUNE_PROXY_SECRET proves a request came through the proxy in front of the control plane, so a step that held it could sign in as any member; remove it from env and docker.env", nil},
	{aRunner + "credentials: [{name: A-KEY, hosts: [a.example.com]}]\n", `credentials: invalid environment variable name "A-KEY"`, nil},
	{aRunner + "credentials: [{name: A_KEY, hosts: [a.example.com]}, {name: A_KEY, hosts: [b.example.com]}]\n", "credentials: A_KEY is listed twice", nil},
	{aRunner + "credentials: [{name: A_KEY, hosts: [a.example.com]}]\nenv: [A_KEY]\n", "credentials: A_KEY is in env too, which gives every step its value; remove it from env", nil},
	{aRunner + "credentials: [{name: A_KEY, hosts: [a.example.com]}]\ndocker: {image: img, env: [A_KEY]}\n", "credentials: A_KEY is in env too, which gives every step its value; remove it from env", nil},
	{aRunner + "credentials: [{name: GH_TOKEN, hosts: [github.com]}]\n", "credentials: Tsune sets GH_TOKEN itself; the forge token already stays with the runner, so remove it", nil},
	{aRunner + "credentials: [{name: GITHUB_TOKEN, hosts: [github.com]}]\n", "credentials: Tsune sets GITHUB_TOKEN itself; the forge token already stays with the runner, so remove it", nil},
	{aRunner + "credentials: [{name: TSUNE_READ_TOKEN, hosts: [github.com]}]\n", "credentials: Tsune sets TSUNE_READ_TOKEN itself; the forge token already stays with the runner, so remove it", nil},
	{aRunner + "credentials: [{name: A_KEY, hosts: [a.example.com], file: a.key}]\nkubernetes: {secret: s}\n", "credentials: A_KEY: a Kubernetes runner reads it from the key A_KEY of the Secret s; remove file", nil},
	{aRunner + "credentials: [{name: A_KEY}]\n", "credentials: A_KEY needs hosts, the hosts that may receive it, such as [api.anthropic.com]", nil},
	{aRunner + "credentials: [{name: A_KEY, hosts: [\"*.example.com\"]}]\n", `credentials: A_KEY: "*.example.com" is not a host name; a wildcard or a URL does not work here`, nil},
	{aRunner + "credentials: [{name: A_KEY, hosts: [\"a.example.com:8443\"]}]\nkubernetes: {secret: s}\n", `credentials: A_KEY: "a.example.com:8443": the cluster's egress proxy reaches only port 443; remove the port`, nil},
	{aRunner + "labels: [\"\"]\n", `labels: invalid label "": must start with a letter or digit and contain only letters, digits, dots, hyphens and underscores`, nil},
	{aRunner + "labels: [\"has space\"]\n", `labels: invalid label "has space": must start with a letter or digit and contain only letters, digits, dots, hyphens and underscores`, nil},
	{aRunner + "kubernetes: {secret: s}\ndocker: {image: img}\n", "configure only one of docker and kubernetes", nil},
	{aRunner + "acp: [/usr/local/bin/opencode]\n", `acp: the program in "acp:/usr/local/bin/opencode" must be a plain name: letters, digits and . _ -, starting with a letter or digit`, nil},
	{aRunner + "acp: [\"opencode acp\"]\n", `acp: the program in "acp:opencode acp" must be a plain name: letters, digits and . _ -, starting with a letter or digit`, nil},
	{aRunner + "acp: [-opencode]\n", `acp: the program in "acp:-opencode" must be a plain name: letters, digits and . _ -, starting with a letter or digit`, nil},
	{aRunner + "acp: [opencode]\nkubernetes: {secret: s}\n", "acp: a runner on kubernetes cannot see what its steps run on, so it takes any run; remove acp", nil},
	{aRunner + "acp: [opencode]\ndocker: {image: img, harnesses: [claude]}\n", "acp: a Docker runner with docker.harnesses offers only those and does not look in its image; name each program there as acp:<program>, or remove docker.harnesses", nil},
	{aRunner + "login: true\nkubernetes: {secret: s}\n", "login: Kubernetes runners do not support login", nil},
	{aRunner + "login: true\ndocker: {image: img}\n", "login: Docker runners do not support login", nil},
	{aRunner + "step_users: [nobody]\nkubernetes: {secret: s}\n", "step_users: only a local runner starts steps as another user, and this runner is kubernetes", nil},
	{aRunner + "step_users: [nobody]\ndocker: {image: img}\n", "step_users: only a local runner starts steps as another user, and this runner is docker", nil},
	{aRunner + "step_users: [nobody]\ndocker: {image: img, runtime: runsc}\n", "step_users: only a local runner starts steps as another user, and this runner is docker (runsc)", nil},
	{aRunner + "warm_workspaces: true\nkubernetes: {secret: s}\n", "warm_workspaces: a Kubernetes runner does not support warm workspaces; remove the setting", nil},
	{aRunner + "login: {copy: [/etc/passwd]}\nsandbox: {enabled: true}\n", `login.copy: "/etc/passwd" must name a path below your home directory, such as .claude/skills`, nil},
	{aRunner + "login: {copy: [../.ssh]}\nsandbox: {enabled: true}\n", `login.copy: "../.ssh" must name a path below your home directory, such as .claude/skills`, nil},
	{aRunner + "login: {copy: [.]}\nsandbox: {enabled: true}\n", `login.copy: "." must name a path below your home directory, such as .claude/skills`, nil},
	{aRunner + "login: {copy: [\"\"]}\nsandbox: {enabled: true}\n", `login.copy: "" must name a path below your home directory, such as .claude/skills`, nil},
	{aRunner + "login: {copy: [.claude/skills]}\n", "login.copy: only a sandboxed run has a private home to copy into; set sandbox.enabled: true, or remove copy, since an unsandboxed login run already uses your real home", nil},
	{aRunner + "sandbox: {enabled: true}\nkubernetes: {secret: s}\n", "sandbox: Kubernetes runners isolate steps in pods; remove the sandbox block", nil},
	{aRunner + "sandbox: {enabled: true}\ndocker: {image: img}\n", "sandbox: Docker runners isolate steps in containers; remove the sandbox block", nil},
	{aRunner + "sandbox: {enabled: true, read: [\"\"]}\n", "sandbox.read: a path is empty", nil},
	{aRunner + "sandbox: {enabled: true, write: [\"\"]}\n", "sandbox.write: a path is empty", nil},
	{aRunner + "docker: {}\n", "docker: image is required", nil},
	{aRunner + "docker: {image: --evil}\n", `docker: invalid image "--evil"`, nil},
	{aRunner + "docker: {image: img, runtime: --bad}\n", `docker: invalid runtime "--bad"`, nil},
	{aRunner + "docker: {image: img, network: \"bad net\"}\n", `docker: invalid network "bad net"`, nil},
	{aRunner + "docker: {image: img, allowed_hosts: [\"https://github.com\"]}\n", `docker: allowed_hosts entry "https://github.com" is not a host name`, nil},
	{aRunner + "docker: {image: img, memory: 4tb}\n", `docker: invalid memory limit "4tb" (expected e.g. 4g or 512m)`, nil},
	{aRunner + "docker: {image: img, cpus: -1}\n", "docker: cpus must be positive", nil},
	{aRunner + "docker: {image: img, cpus: .nan}\n", "docker: cpus must be positive", nil},
	{aRunner + "docker: {image: img, pids_limit: -5}\n", "docker: pids_limit must be positive", nil},
	{aRunner + "docker: {image: img, env: [BAD=VAR]}\n", `docker.env: invalid environment variable name "BAD=VAR"`, nil},
	{aRunner + "docker: {image: img, harnesses: [unknown]}\n", `docker.harnesses: harness must be one of agy, claude, codex, pi or acp:<program>, not "unknown"`, nil},
	{aRunner + "docker: {image: img, harnesses: [acp]}\n", `docker.harnesses: harness must be one of agy, claude, codex, pi or acp:<program>, not "acp"`, nil},
	{aRunner + "docker: {image: img, harnesses: [\"acp:bin/opencode\"]}\n", `docker.harnesses: the program in "acp:bin/opencode" must be a plain name: letters, digits and . _ -, starting with a letter or digit`, nil},
	{"slots: -1\n", "control_plane must be an http or https URL with no user name or password", nil},
	{aRunner + "slots: -1\nenv: [BAD=NAME]\n", "slots must be positive", nil},
	{aRunner + "env: [BAD=NAME]\ncredentials: [{name: A_KEY}]\n", `env: invalid environment variable name "BAD=NAME"`, nil},
	{aRunner + "credentials: [{name: A_KEY}]\nlabels: [\"\"]\n", "credentials: A_KEY needs hosts, the hosts that may receive it, such as [api.anthropic.com]", nil},
	{aRunner + "labels: [\"\"]\nkubernetes: {secret: s}\ndocker: {image: img}\n", `labels: invalid label "": must start with a letter or digit and contain only letters, digits, dots, hyphens and underscores`, nil},
	{aRunner + "kubernetes: {secret: s}\ndocker: {image: img}\nacp: [-opencode]\n", "configure only one of docker and kubernetes", nil},
	{aRunner + "acp: [-opencode]\nlogin: true\nkubernetes: {secret: s}\n", `acp: the program in "acp:-opencode" must be a plain name: letters, digits and . _ -, starting with a letter or digit`, nil},
	{aRunner + "login: true\nstep_users: [nobody]\nkubernetes: {secret: s}\n", "login: Kubernetes runners do not support login", nil},
	{aRunner + "step_users: [nobody]\nwarm_workspaces: true\nkubernetes: {secret: s}\n", "step_users: only a local runner starts steps as another user, and this runner is kubernetes", nil},
	{aRunner + "warm_workspaces: true\nenv: [TSUNE_PROXY_SECRET]\nkubernetes: {secret: s}\n", "warm_workspaces: a Kubernetes runner does not support warm workspaces; remove the setting", nil},
	{aRunner + "env: [TSUNE_PROXY_SECRET]\nlogin: {copy: [.]}\n", "TSUNE_PROXY_SECRET proves a request came through the proxy in front of the control plane, so a step that held it could sign in as any member; remove it from env and docker.env", nil},
	{aRunner + "login: {copy: [.]}\nsandbox: {enabled: true}\ndocker: {image: img}\n", "login: Docker runners do not support login", nil},
	{aRunner + "sandbox: {enabled: true}\ndocker: {}\n", "sandbox: Docker runners isolate steps in containers; remove the sandbox block", nil},
}
