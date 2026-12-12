package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeTestFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLoadConfigAppliesDefaults(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "config.yaml")
	writeTestFile(t, path, "")
	loaded, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	server := loaded.Server
	if server.Listen != "127.0.0.1:7331" || server.DefaultPipeline != "default" || server.RunDeadline() != time.Hour || server.QueueDeadline() != 0 {
		t.Fatalf("server = %+v", server)
	}
	if server.Database != filepath.Join(directory, ".jidoka", "jobs.db") || server.Factory != filepath.Join(directory, "factory") {
		t.Fatalf("paths = %q, %q", server.Database, server.Factory)
	}
	if loaded.Path() != path {
		t.Fatalf("path = %q", loaded.Path())
	}
	// A person merges every pull request until github.auto_merge: true says
	// Jidoka may.
	if loaded.GitHub.AutoMerges() {
		t.Fatal("auto-merge is on by default")
	}
	if loaded.GitHub.StewardRetryLimit() != DefaultStewardRetries {
		t.Fatalf("steward_retries default = %d, want %d", loaded.GitHub.StewardRetryLimit(), DefaultStewardRetries)
	}
	if server.EffectiveRetentionDays() != DefaultRetentionDays || server.BlobRetention() != 30*24*time.Hour {
		t.Fatalf("retention defaults = (%d, %s)", server.EffectiveRetentionDays(), server.BlobRetention())
	}
	if server.EffectiveOutputRetentionDays() != DefaultOutputRetentionDays || server.OutputRetention() != 7*24*time.Hour {
		t.Fatalf("output retention defaults = (%d, %s)", server.EffectiveOutputRetentionDays(), server.OutputRetention())
	}
	if server.EffectiveCheckpointRetentionDays() != DefaultCheckpointRetentionDays || server.CheckpointRetention() != 7*24*time.Hour {
		t.Fatalf("checkpoint retention defaults = (%d, %s)", server.EffectiveCheckpointRetentionDays(), server.CheckpointRetention())
	}
}

func TestLoadConfigReadsTheCurrentDirectoryByDefault(t *testing.T) {
	directory := t.TempDir()
	t.Chdir(directory)
	writeTestFile(t, filepath.Join(directory, "config.yaml"), "github:\n  handle: bot\n")
	loaded, err := LoadConfig("")
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Path() != filepath.Join(directory, "config.yaml") || loaded.GitHub.Handle != "bot" {
		t.Fatalf("loaded %q with handle %q", loaded.Path(), loaded.GitHub.Handle)
	}
}

func TestLoadConfigReadsEveryKeyAndResolvesPaths(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "config.yaml")
	writeTestFile(t, path, `server:
  listen: 10.0.0.5:7331
  public_url: https://jidoka.example.com/
  database: data/jobs.db
  factory: factory
  default_pipeline: maintainer
  run_timeout: 15m
  queue_timeout: 4h
  retention_days: 14
  output_retention_days: 2
  checkpoint_retention_days: 3
  tls_cert: tls.crt
  tls_key: tls.key

github:
  handle: jidoka-bot
  repositories: [owner/one, owner/two]
  auto_merge: false
  steward_retries: 3

notify:
  webhook: https://hooks.slack.com/services/T000/B000/secret
`)
	loaded, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	server := loaded.Server
	if server.Listen != "10.0.0.5:7331" || server.PublicURL != "https://jidoka.example.com" || server.DefaultPipeline != "maintainer" || server.RunDeadline() != 15*time.Minute || server.QueueDeadline() != 4*time.Hour {
		t.Fatalf("server = %+v", server)
	}
	if server.EffectiveRetentionDays() != 14 || server.BlobRetention() != 14*24*time.Hour {
		t.Fatalf("retention = (%d, %s)", server.EffectiveRetentionDays(), server.BlobRetention())
	}
	if server.EffectiveOutputRetentionDays() != 2 || server.OutputRetention() != 2*24*time.Hour {
		t.Fatalf("output retention = (%d, %s)", server.EffectiveOutputRetentionDays(), server.OutputRetention())
	}
	if server.EffectiveCheckpointRetentionDays() != 3 || server.CheckpointRetention() != 3*24*time.Hour {
		t.Fatalf("checkpoint retention = (%d, %s)", server.EffectiveCheckpointRetentionDays(), server.CheckpointRetention())
	}
	for got, want := range map[string]string{server.Database: "data/jobs.db", server.Factory: "factory", server.TLSCert: "tls.crt", server.TLSKey: "tls.key"} {
		if got != filepath.Join(directory, filepath.FromSlash(want)) {
			t.Fatalf("path = %q, want it under %q", got, directory)
		}
	}
	if loaded.GitHub.Handle != "jidoka-bot" || strings.Join(loaded.GitHub.Repositories, ",") != "owner/one,owner/two" || loaded.GitHub.AutoMerges() || loaded.GitHub.StewardRetryLimit() != 3 {
		t.Fatalf("github = %+v", loaded.GitHub)
	}
	if loaded.Notify.Webhook != "https://hooks.slack.com/services/T000/B000/secret" {
		t.Fatalf("notify = %+v", loaded.Notify)
	}
}

func TestLoadConfigNamesOldKeys(t *testing.T) {
	for _, test := range []struct{ body, key string }{
		{"server:\n  state: factory\n", "state on line 2"},
		{"server:\n  worker_token_file: worker.token\n", "worker_token_file"},
		{"server:\n  max_concurrent_jobs: 2\n", "max_concurrent_jobs"},
		{"commands:\n  plan:\n    executor: codex\n", "commands on line 1"},
		{"workflows:\n  factory: {}\n", "workflows"},
		{"storage:\n  backend: local\n", "storage"},
		{"server:\n  max_turns_without_human: 5\n", "max_turns_without_human"},
		{"server:\n  orchestrator: durable\n", "orchestrator on line 2"},
	} {
		path := filepath.Join(t.TempDir(), "config.yaml")
		writeTestFile(t, path, test.body)
		if _, err := LoadConfig(path); err == nil || !strings.Contains(err.Error(), "unknown key "+test.key) {
			t.Fatalf("%q: error = %v", test.body, err)
		}
	}
}

func TestLoadConfigRejectsInvalidValues(t *testing.T) {
	for _, test := range []struct{ body, want string }{
		{"server:\n  run_timeout: soon\n", "run_timeout"},
		{"server:\n  run_timeout: -1m\n", "run_timeout"},
		{"server:\n  queue_timeout: soon\n", "queue_timeout"},
		{"server:\n  queue_timeout: 0s\n", "queue_timeout"},
		{"server:\n  retention_days: 0\n", "server.retention_days"},
		{"server:\n  retention_days: -5\n", "server.retention_days"},
		{"server:\n  retention_days: 3651\n", "server.retention_days"},
		{"server:\n  output_retention_days: 0\n", "server.output_retention_days"},
		{"server:\n  output_retention_days: 3651\n", "server.output_retention_days"},
		{"server:\n  checkpoint_retention_days: 0\n", "server.checkpoint_retention_days"},
		{"server:\n  checkpoint_retention_days: -1\n", "server.checkpoint_retention_days"},
		{"server:\n  checkpoint_retention_days: 3651\n", "server.checkpoint_retention_days"},
		{"server:\n  tls_cert: tls.crt\n", "tls_cert and tls_key"},
		{"server:\n  public_url: jidoka.example.com\n", "public_url"},
		{"server:\n  public_url: ftp://jidoka.example.com\n", "public_url"},
		{"notify:\n  webhook: hooks.slack.com/services/a/b/c\n", "notify.webhook"},
		{"notify:\n  webhook: ftp://hooks.example.com/hook\n", "notify.webhook"},
		{"notify:\n  email: ops@example.com\n", "unknown key email"},
		{"github:\n  steward_retries: -1\n", "github.steward_retries"},
		{"github:\n  steward_retries: 6\n", "github.steward_retries"},
		{"server: [", "parse config"},
		{"server:\n  run_timeout: [1]\n", "parse config"},
		{"github:\n  handle: one\n---\ngithub:\n  handle: two\n", "only one YAML document"},
	} {
		path := filepath.Join(t.TempDir(), "config.yaml")
		writeTestFile(t, path, test.body)
		if _, err := LoadConfig(path); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Fatalf("%q: error = %v", test.body, err)
		}
	}
}

func TestLoadConfigTakesEachRetentionFromOneDayToItsCap(t *testing.T) {
	for _, key := range []string{"retention_days", "output_retention_days", "checkpoint_retention_days"} {
		for _, days := range []int{1, MaxRetentionDays} {
			path := filepath.Join(t.TempDir(), "config.yaml")
			writeTestFile(t, path, fmt.Sprintf("server:\n  %s: %d\n", key, days))
			loaded, err := LoadConfig(path)
			if err != nil {
				t.Fatalf("%s: %d: %v", key, days, err)
			}
			server := loaded.Server
			got := map[string]int{
				"retention_days":            server.EffectiveRetentionDays(),
				"output_retention_days":     server.EffectiveOutputRetentionDays(),
				"checkpoint_retention_days": server.EffectiveCheckpointRetentionDays(),
			}[key]
			if got != days {
				t.Fatalf("%s: %d read as %d", key, days, got)
			}
		}
	}
}

func TestLoadConfigReadsTheGitHubApp(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "config.yaml")
	writeTestFile(t, path, "github:\n  handle: bot\n  app:\n    id: 123\n    private_key_file: keys/app.pem\n")
	loaded, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if app := loaded.GitHub.App; app == nil || app.ID != 123 || app.PrivateKeyFile != filepath.Join(directory, "keys", "app.pem") {
		t.Fatalf("app = %+v", loaded.GitHub.App)
	}
	for _, test := range []struct{ body, want string }{
		{"github:\n  app:\n    private_key_file: app.pem\n", "github.app.id"},
		{"github:\n  app:\n    id: 1\n", "github.app.private_key_file"},
		{"github:\n  app:\n    id: 1\n    private_key: secret\n", "unknown key private_key"},
	} {
		writeTestFile(t, path, test.body)
		if _, err := LoadConfig(path); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Fatalf("%q: error = %v", test.body, err)
		}
	}
}

func TestExampleConfigurationLoads(t *testing.T) {
	loaded, err := LoadConfig(filepath.Join("..", "..", "examples", "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Server.DefaultPipeline != "default" || loaded.GitHub.Handle == "" {
		t.Fatalf("example = %+v", loaded)
	}
}

func TestLoadConfigExplainsAnOldTOMLFile(t *testing.T) {
	directory := t.TempDir()
	t.Chdir(directory)
	writeTestFile(t, filepath.Join(directory, "config.toml"), "[github]\nhandle = \"bot\"\n")
	for _, path := range []string{"", filepath.Join(directory, "config.toml")} {
		if _, err := LoadConfig(path); err == nil || !strings.Contains(err.Error(), "is TOML, and Jidoka now reads YAML. Rewrite it as "+filepath.Join(directory, "config.yaml")) {
			t.Fatalf("%q: error = %v", path, err)
		}
	}
}

func TestLinearIsOffUntilTeamsAreSet(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	writeTestFile(t, path, "github:\n  handle: jidoka-bot\n")
	loaded, err := LoadConfig(path)
	if err != nil || loaded.Linear.Enabled() {
		t.Fatalf("linear = %+v, err = %v", loaded.Linear, err)
	}
	writeTestFile(t, path, "linear:\n  app_user_id: app-user\n")
	if _, err := LoadConfig(path); err == nil || !strings.Contains(err.Error(), "set projects or teams") {
		t.Fatalf("error = %v", err)
	}
}

func TestLinearProjectsTurnLinearOn(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	t.Setenv(LinearTokenEnv, "lin_oauth_token")
	writeTestFile(t, path, "linear:\n  app_user_id: app-user\n  allowed_users: [octo]\n  projects:\n    Jidoka: owner/jidoka\n    Airtime: owner/airtime\n")
	loaded, err := LoadConfig(path)
	if err != nil || !loaded.Linear.Enabled() || loaded.Linear.Projects["Airtime"] != "owner/airtime" || len(loaded.Linear.Teams) != 0 {
		t.Fatalf("linear = %+v, err = %v", loaded.Linear, err)
	}
	writeTestFile(t, path, "linear:\n  app_user_id: app-user\n  allowed_users: [octo]\n  projects:\n    Airtime: \"\"\n")
	if _, err := LoadConfig(path); err == nil || !strings.Contains(err.Error(), "each project needs a name or ID and a repository") {
		t.Fatalf("error = %v", err)
	}
}

func TestLinearNeedsATokenAndATrigger(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	writeTestFile(t, path, "linear:\n  app_user_id: app-user\n  allowed_users: [octo]\n  teams:\n    ENG: owner/repo\n")
	t.Setenv(LinearTokenEnv, "")
	t.Setenv(LinearClientIDEnv, "")
	t.Setenv(LinearClientSecretEnv, "")
	// Only the control plane signs in to Linear, so loading the file does not
	// need the credentials; CheckCredentials asks for them.
	loaded, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("no token: error = %v", err)
	}
	if err := loaded.Linear.CheckCredentials(); err == nil || !strings.Contains(err.Error(), LinearTokenEnv) || !strings.Contains(err.Error(), LinearClientIDEnv) {
		t.Fatalf("no token: error = %v", err)
	}
	t.Setenv(LinearTokenEnv, " lin_oauth_token ")
	loaded, err = LoadConfig(path)
	if err == nil {
		err = loaded.Linear.CheckCredentials()
	}
	if err != nil || loaded.Linear.Token != "lin_oauth_token" || loaded.Linear.MaxJobsPerHour != 20 || loaded.Linear.Poll != time.Minute {
		t.Fatalf("linear = %+v, err = %v", loaded.Linear, err)
	}
	writeTestFile(t, path, "linear:\n  app_user_id: app-user\n  allowed_users: [octo]\n  poll_interval: 2m\n  teams:\n    ENG: owner/repo\n")
	if loaded, err := LoadConfig(path); err != nil || loaded.Linear.Poll != 2*time.Minute {
		t.Fatalf("poll = %v, err = %v", loaded.Linear.Poll, err)
	}
	for _, interval := range []string{"1s", "soon"} {
		writeTestFile(t, path, "linear:\n  app_user_id: app-user\n  allowed_users: [octo]\n  poll_interval: "+interval+"\n  teams:\n    ENG: owner/repo\n")
		if _, err := LoadConfig(path); err == nil || !strings.Contains(err.Error(), "poll_interval") {
			t.Fatalf("poll_interval %s: error = %v", interval, err)
		}
	}
	writeTestFile(t, path, "linear:\n  app_user_id: app-user\n  teams:\n    ENG: owner/repo\n")
	if _, err := LoadConfig(path); err == nil || !strings.Contains(err.Error(), "allowed_users") {
		t.Fatalf("no allowed users: error = %v", err)
	}
	writeTestFile(t, path, "linear:\n  allowed_users: [octo]\n  teams:\n    ENG: owner/repo\n")
	if _, err := LoadConfig(path); err == nil || !strings.Contains(err.Error(), "app_user_id") {
		t.Fatalf("no trigger: error = %v", err)
	}
	writeTestFile(t, path, "linear:\n  token: in-the-file\n  teams:\n    ENG: owner/repo\n")
	if _, err := LoadConfig(path); err == nil || !strings.Contains(err.Error(), "unknown key token") {
		t.Fatalf("token in the file: error = %v", err)
	}
}

func TestLinearClientCredentialsComeFromTheEnvironment(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	writeTestFile(t, path, "linear:\n  app_user_id: app-user\n  allowed_users: [octo]\n  teams:\n    ENG: owner/repo\n")
	t.Setenv(LinearTokenEnv, "")
	t.Setenv(LinearClientIDEnv, " client-id ")
	t.Setenv(LinearClientSecretEnv, "")
	loaded, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := loaded.Linear.CheckCredentials(); err == nil || !strings.Contains(err.Error(), "set both") {
		t.Fatalf("no secret: error = %v", err)
	}
	// A secret without an ID is as incomplete, even with a fixed token set.
	t.Setenv(LinearClientIDEnv, "")
	t.Setenv(LinearClientSecretEnv, "client-secret")
	t.Setenv(LinearTokenEnv, "lin_oauth_token")
	if loaded, err = LoadConfig(path); err == nil {
		err = loaded.Linear.CheckCredentials()
	}
	if err == nil || !strings.Contains(err.Error(), "set both") {
		t.Fatalf("no ID: error = %v", err)
	}
	t.Setenv(LinearTokenEnv, "")
	t.Setenv(LinearClientIDEnv, " client-id ")
	t.Setenv(LinearClientSecretEnv, " client-secret ")
	loaded, err = LoadConfig(path)
	if err == nil {
		err = loaded.Linear.CheckCredentials()
	}
	if err != nil || loaded.Linear.ClientID != "client-id" || loaded.Linear.ClientSecret != "client-secret" || !loaded.Linear.UsesClientCredentials() {
		t.Fatalf("linear = %+v, err = %v", loaded.Linear, err)
	}
	// The client credentials renew themselves, so they win over a fixed token.
	t.Setenv(LinearTokenEnv, "lin_oauth_token")
	loaded, err = LoadConfig(path)
	if err != nil || !loaded.Linear.UsesClientCredentials() || loaded.Linear.Token != "" {
		t.Fatalf("both set: linear = %+v, err = %v", loaded.Linear, err)
	}
	writeTestFile(t, path, "linear:\n  client_secret: in-the-file\n  teams:\n    ENG: owner/repo\n")
	if _, err := LoadConfig(path); err == nil || !strings.Contains(err.Error(), "unknown key client_secret") {
		t.Fatalf("secret in the file: error = %v", err)
	}
}

func TestLoadConfigStewardRetriesBounds(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
		want int
	}{
		{"disabled", "github:\n  steward_retries: 0\n", 0},
		{"default omitted", "github:\n  handle: bot\n", DefaultStewardRetries},
		{"max allowed", "github:\n  steward_retries: 5\n", MaxStewardRetries},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.yaml")
			writeTestFile(t, path, tc.body)
			loaded, err := LoadConfig(path)
			if err != nil {
				t.Fatalf("LoadConfig failed: %v", err)
			}
			if got := loaded.GitHub.StewardRetryLimit(); got != tc.want {
				t.Fatalf("StewardRetryLimit() = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestPostgresURLAndRedaction(t *testing.T) {
	for _, dsn := range []string{
		"postgres://user:secret@db.example.com:5432/jidoka?sslmode=require",
		"POSTGRESQL://user:secret@db.example.com/jidoka",
		"postgres://user:secret@/jidoka?host=/cloudsql/proj:us-central1:inst",
	} {
		if !IsPostgresURL(dsn) {
			t.Fatalf("IsPostgresURL(%q) = false, want true", dsn)
		}
		redacted := RedactDatabaseURL(dsn)
		if strings.Contains(redacted, "secret") {
			t.Fatalf("RedactDatabaseURL(%q) leaked password: %q", dsn, redacted)
		}
	}
	if IsPostgresURL(".jidoka/jobs.db") || IsPostgresURL("/var/lib/jidoka/jobs.db") {
		t.Fatal("IsPostgresURL matched sqlite file path")
	}
	if got := RedactDatabaseURL(".jidoka/jobs.db"); got != ".jidoka/jobs.db" {
		t.Fatalf("RedactDatabaseURL sqlite path = %q", got)
	}
	// Malformed URL with unescaped special characters in password must still redact cleanly.
	malformed := "postgres://user:p@ss%ZZ#word@db.example.com:5432/jidoka?password=leak"
	redactedMalformed := RedactDatabaseURL(malformed)
	if strings.Contains(redactedMalformed, "p@ss") || strings.Contains(redactedMalformed, "word") || strings.Contains(redactedMalformed, "leak") {
		t.Fatalf("RedactDatabaseURL malformed leaked secret: %q", redactedMalformed)
	}
	// Query-param password redaction, including malformed query encodings.
	queryPass := "postgres://user@db.example.com/jidoka?password=topsecret&sslmode=require"
	if got := RedactDatabaseURL(queryPass); strings.Contains(got, "topsecret") {
		t.Fatalf("RedactDatabaseURL query password leaked: %q", got)
	}
	malformedQuery := "postgres://user@db.example.com/jidoka?password=secret%ZZ"
	if got := RedactDatabaseURL(malformedQuery); strings.Contains(got, "secret") {
		t.Fatalf("RedactDatabaseURL malformed query leaked secret: %q", got)
	}
}

func TestDatabaseURLEnvOverridesConfigAndSkipsPathResolution(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	writeTestFile(t, path, "server:\n  database: .jidoka/jobs.db\ngithub:\n  handle: bot\n")

	wantDSN := "postgres://jidoka:pass@/jidoka?host=/cloudsql/proj:region:inst"
	t.Setenv(DatabaseURLEnv, wantDSN)

	loaded, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if loaded.Server.Database != wantDSN {
		t.Fatalf("Server.Database = %q, want %q", loaded.Server.Database, wantDSN)
	}
}

func TestPortFallbackSafetyAndNotifyWebhookEnv(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")

	// 1. Local dev (no K_SERVICE, no public_url): PORT is ignored to avoid accidental 0.0.0.0 exposure.
	writeTestFile(t, path, "github:\n  handle: bot\n")
	t.Setenv("PORT", "8080")
	t.Setenv("K_SERVICE", "")
	loaded, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("local PORT LoadConfig: %v", err)
	}
	if loaded.Server.Listen != defaultListen {
		t.Fatalf("local listen = %q, want %q", loaded.Server.Listen, defaultListen)
	}

	// 2. Cloud Run (K_SERVICE set, listen omitted): PORT binds :8080.
	t.Setenv("K_SERVICE", "jidoka")
	loaded, err = LoadConfig(path)
	if err != nil {
		t.Fatalf("Cloud Run PORT LoadConfig: %v", err)
	}
	if loaded.Server.Listen != ":8080" {
		t.Fatalf("Cloud Run listen = %q, want :8080", loaded.Server.Listen)
	}

	// 3. Explicit server.listen always wins over PORT.
	writeTestFile(t, path, "server:\n  listen: 127.0.0.1:9000\ngithub:\n  handle: bot\n")
	loaded, err = LoadConfig(path)
	if err != nil {
		t.Fatalf("explicit listen LoadConfig: %v", err)
	}
	if loaded.Server.Listen != "127.0.0.1:9000" {
		t.Fatalf("explicit listen = %q, want 127.0.0.1:9000", loaded.Server.Listen)
	}

	// 4. public_url set with omitted listen honors PORT.
	t.Setenv("K_SERVICE", "")
	writeTestFile(t, path, "server:\n  public_url: https://jidoka.example.com\ngithub:\n  handle: bot\n")
	loaded, err = LoadConfig(path)
	if err != nil {
		t.Fatalf("public_url PORT LoadConfig: %v", err)
	}
	if loaded.Server.Listen != ":8080" {
		t.Fatalf("public_url listen = %q, want :8080", loaded.Server.Listen)
	}

	// 5. Invalid PORT fails closed when gated on.
	for _, bad := range []string{"0", "70000", "abc"} {
		t.Setenv("PORT", bad)
		if _, err := LoadConfig(path); err == nil {
			t.Fatalf("expected error for invalid PORT=%q", bad)
		}
	}
	t.Setenv("PORT", "8080")

	// 6. NOTIFY_WEBHOOK_URL overrides notify.webhook and validates URL.
	t.Setenv(NotifyWebhookEnv, "https://hooks.example.com/secret-token")
	loaded, err = LoadConfig(path)
	if err != nil {
		t.Fatalf("NOTIFY_WEBHOOK_URL LoadConfig: %v", err)
	}
	if loaded.Notify.Webhook != "https://hooks.example.com/secret-token" {
		t.Fatalf("Notify.Webhook = %q", loaded.Notify.Webhook)
	}
	t.Setenv(NotifyWebhookEnv, "ftp://bad.example.com/hook")
	if _, err := LoadConfig(path); err == nil {
		t.Fatal("expected error for invalid NOTIFY_WEBHOOK_URL scheme")
	}
}

func TestTheEnvironmentSaysHowPeopleReachTheControlPlane(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	writeTestFile(t, path, `server:
  listen: 0.0.0.0:7331
  public_url: http://localhost:7331
github:
  handle: bot
`)
	t.Setenv(ListenEnv, "127.0.0.1:7331")
	t.Setenv(PublicURLEnv, "https://jidoka.example.net/")
	t.Setenv(TrustedProxyHopsEnv, "1")
	t.Setenv(AllowTokenOnlyPublicEnv, "true")
	loaded, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if loaded.Server.Listen != "127.0.0.1:7331" {
		t.Errorf("Listen = %q, want the environment's", loaded.Server.Listen)
	}
	if loaded.Server.PublicURL != "https://jidoka.example.net" {
		t.Errorf("PublicURL = %q, want the environment's, without the trailing slash", loaded.Server.PublicURL)
	}
	if loaded.Server.TrustedProxyHops != 1 {
		t.Errorf("TrustedProxyHops = %d, want 1", loaded.Server.TrustedProxyHops)
	}
	if !loaded.Auth.AllowTokenOnlyPublic {
		t.Error("AllowTokenOnlyPublic = false, want true")
	}

	for name, value := range map[string]string{
		PublicURLEnv:            "ftp://jidoka.example.net",
		TrustedProxyHopsEnv:     "11",
		AllowTokenOnlyPublicEnv: "yes please",
		GitHubSignInEnv:         "on",
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(name, value)
			_, err := LoadConfig(path)
			if err == nil || !strings.Contains(err.Error(), name) {
				t.Fatalf("LoadConfig(%s=%q) error = %v, want one that names %s", name, value, err, name)
			}
		})
	}
	t.Setenv(TrustedProxyHopsEnv, "one")
	if _, err := LoadConfig(path); err == nil {
		t.Fatal("LoadConfig accepted trusted proxy hops that are not a number")
	}
}

func TestTheEnvironmentTurnsOnGitHubSignIn(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	writeTestFile(t, path, `server:
  public_url: https://jidoka.example.net
github:
  handle: bot
`)
	t.Setenv(GitHubSignInEnv, "true")
	loaded, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if !loaded.Auth.GitHub.Enabled {
		t.Error("GitHub.Enabled = false, want the environment's true")
	}
	if loaded.Auth.TokenSigninEnabled() {
		t.Error("token sign-in is on, want it off by default once GitHub sign-in is on")
	}
}

func TestTheEnvironmentCanTurnTokenOnlyPublicSignInOff(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	writeTestFile(t, path, `server:
  public_url: https://jidoka.example.net
auth:
  allow_token_only_public: true
github:
  handle: bot
`)
	t.Setenv(AllowTokenOnlyPublicEnv, "false")
	loaded, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if loaded.Auth.AllowTokenOnlyPublic {
		t.Error("AllowTokenOnlyPublic = true, want the environment's false over the file's true")
	}
}

func TestCloudRunConfigExampleLoads(t *testing.T) {
	t.Setenv("K_SERVICE", "jidoka")
	t.Setenv("PORT", "8080")
	t.Setenv(DatabaseURLEnv, "postgres://jidoka:pass@/jidoka?host=/cloudsql/proj:us-central1:inst")
	t.Setenv(GitHubOAuthClientIDEnv, "client-id")
	t.Setenv(GitHubOAuthClientSecretEnv, "client-secret")

	loaded, err := LoadConfig(filepath.Join("..", "..", "deploy", "cloudrun", "config.example.yaml"))
	if err != nil {
		t.Fatalf("LoadConfig(deploy/cloudrun/config.example.yaml): %v", err)
	}
	if loaded.Server.Listen != ":8080" {
		t.Fatalf("Listen = %q, want :8080", loaded.Server.Listen)
	}
	if len(loaded.Server.TrustedProxies) == 0 || loaded.Server.TrustedProxyHops != 1 {
		t.Fatalf("TrustedProxies = %v with %d hops, want Cloud Run's front end, 1 hop", loaded.Server.TrustedProxies, loaded.Server.TrustedProxyHops)
	}
	if !IsPostgresURL(loaded.Server.Database) {
		t.Fatalf("Database = %q, want postgres URL", loaded.Server.Database)
	}
	if !loaded.Auth.GitHub.Enabled {
		t.Fatal("expected auth.github.enabled = true")
	}
	if loaded.GitHub.App == nil || loaded.GitHub.App.PrivateKeyFile != "/secrets/github-app.pem" {
		t.Fatalf("GitHub.App = %+v", loaded.GitHub.App)
	}
}

func TestGitHubIssuesDefaultsAndValidation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")

	// Omitted github_issues is disabled cleanly.
	writeTestFile(t, path, "github:\n  handle: jidoka-bot\n  repositories: [owner/one, owner/two]\n")
	loaded, err := LoadConfig(path)
	if err != nil || loaded.GitHubIssues.Enabled() {
		t.Fatalf("disabled github_issues = %+v, err = %v", loaded.GitHubIssues, err)
	}

	// Minimal github_issues with allowed_users applies all defaults.
	t.Setenv(GitHubTokenEnv, " ghp_test_token ")
	writeTestFile(t, path, "github:\n  handle: jidoka-bot\n  repositories: [owner/one, owner/two]\ngithub_issues:\n  allowed_users: [583231, \" 1024 \"]\n")
	loaded, err = LoadConfig(path)
	if err != nil {
		t.Fatalf("minimal github_issues: %v", err)
	}
	gi := loaded.GitHubIssues
	if !gi.Enabled() || gi.Label != "jidoka" || gi.PollSeconds != 60 || gi.PollInterval() != 60*time.Second || gi.MaxJobsPerHour != 10 || gi.Token != "ghp_test_token" {
		t.Fatalf("github_issues defaults = %+v", gi)
	}
	if strings.Join(gi.AllowedUsers, ",") != "583231,1024" || len(gi.Repositories) != 0 {
		t.Fatalf("allowed=%v repos=%v", gi.AllowedUsers, gi.Repositories)
	}
	if err := gi.CheckCredentials(false); err != nil {
		t.Fatalf("CheckCredentials with GH_TOKEN: %v", err)
	}

	// Explicit fields and case-insensitive repository subset.
	writeTestFile(t, path, `github:
  handle: jidoka-bot
  repositories: [owner/one, owner/two]
github_issues:
  label: auto-fix
  in_progress_label: working
  allowed_users: [583231]
  repositories: [Owner/Two, owner/two]
  pipeline: fast
  poll_seconds: 30
  max_jobs_per_hour: 5
`)
	loaded, err = LoadConfig(path)
	if err != nil {
		t.Fatalf("explicit github_issues: %v", err)
	}
	gi = loaded.GitHubIssues
	if gi.Label != "auto-fix" || gi.InProgressLabel != "working" || gi.Pipeline != "fast" || gi.PollSeconds != 30 || gi.MaxJobsPerHour != 5 {
		t.Fatalf("explicit github_issues = %+v", gi)
	}
	if strings.Join(gi.Repositories, ",") != "owner/two" {
		t.Fatalf("repositories = %v, want [owner/two]", gi.Repositories)
	}

	// Missing GH_TOKEN passes LoadConfig, fails CheckCredentials(false), passes CheckCredentials(true).
	t.Setenv(GitHubTokenEnv, "")
	t.Setenv("GITHUB_TOKEN", "")
	loaded, err = LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig without GH_TOKEN: %v", err)
	}
	if err := loaded.GitHubIssues.CheckCredentials(false); err == nil || !strings.Contains(err.Error(), GitHubTokenEnv) {
		t.Fatalf("CheckCredentials(false) = %v", err)
	}
	if err := loaded.GitHubIssues.CheckCredentials(true); err != nil {
		t.Fatalf("CheckCredentials(true) = %v", err)
	}

	// Validation errors.
	for _, tc := range []struct{ body, want string }{
		{"github:\n  repositories: [owner/one]\ngithub_issues:\n  label: jidoka\n", "allowed_users"},
		{"github:\n  repositories: [owner/one]\ngithub_issues:\n  allowed_users: []\n", "allowed_users"},
		{"github:\n  repositories: [owner/one]\ngithub_issues:\n  allowed_users: [octocat]\n", "not a GitHub user ID"},
		{"github:\n  repositories: [owner/one]\ngithub_issues:\n  allowed_users: [\"0\"]\n", "not a GitHub user ID"},
		{"github:\n  repositories: [owner/one]\ngithub_issues:\n  allowed_users: [583231]\n  poll_seconds: 5\n", "poll_seconds"},
		{"github:\n  repositories: [owner/one]\ngithub_issues:\n  allowed_users: [583231]\n  poll_seconds: -1\n", "poll_seconds"},
		{"github:\n  repositories: [owner/one]\ngithub_issues:\n  allowed_users: [583231]\n  max_jobs_per_hour: -1\n", "max_jobs_per_hour"},
		{"github:\n  repositories: [owner/one]\ngithub_issues:\n  allowed_users: [583231]\n  repositories: [owner/other]\n", "must also be listed in github.repositories"},
		{"github:\n  repositories: [owner/one]\ngithub_issues:\n  allowed_users: [583231]\n  repositories: [not-a-repo]\n", "invalid repository"},
		{"github:\n  handle: bot\ngithub_issues:\n  allowed_users: [583231]\n", "github.repositories"},
		{"github:\n  repositories: [owner/one]\ngithub_issues:\n  allowed_users: [583231]\n  label: jidoka\n  in_progress_label: Jidoka\n", "in_progress_label"},
		{"github:\n  repositories: [owner/one]\ngithub_issues:\n  allowed_users: [583231]\n  token: secret\n", "unknown key token"},
	} {
		writeTestFile(t, path, tc.body)
		if _, err := LoadConfig(path); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%q: err = %v, want %q", tc.body, err, tc.want)
		}
	}
}
