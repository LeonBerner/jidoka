package config

import (
	"bytes"
	"errors"
	"fmt"
	"go.yaml.in/yaml/v3"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/LeonBerner/jidoka/internal/forge"
)

const (
	defaultListen     = "127.0.0.1:7331"
	defaultPipeline   = "default"
	defaultRunTimeout = 60 * time.Minute
	maxConfigBytes    = 1 << 20
	maxTokenBytes     = 8 << 10
	StateDir          = ".jidoka"
	defaultDatabase   = StateDir + "/jobs.db"
	defaultFactoryDir = "factory"

	DefaultStewardRetries          = 2
	MaxStewardRetries              = 5
	DefaultRetentionDays           = 30
	DefaultOutputRetentionDays     = 7
	DefaultCheckpointRetentionDays = 7
	MaxRetentionDays               = 3650

	// DatabaseURLEnv holds a PostgreSQL connection URL or a SQLite file path.
	DatabaseURLEnv   = "DATABASE_URL"
	NotifyWebhookEnv = "NOTIFY_WEBHOOK_URL"
)

func IsPostgresURL(dsn string) bool {
	lower := strings.ToLower(strings.TrimSpace(dsn))
	return strings.HasPrefix(lower, "postgres://") || strings.HasPrefix(lower, "postgresql://")
}

// RedactDatabaseURL strips the credentials from a malformed PostgreSQL URL too.
func RedactDatabaseURL(dsn string) string {
	trimmed := strings.TrimSpace(dsn)
	if !IsPostgresURL(trimmed) {
		return dsn
	}
	if parsed, err := url.Parse(trimmed); err == nil {
		if parsed.User != nil {
			if _, hasPass := parsed.User.Password(); hasPass {
				parsed.User = url.UserPassword(parsed.User.Username(), "REDACTED")
			} else if parsed.User.Username() != "" {
				parsed.User = url.User(parsed.User.Username())
			}
		}
		if parsed.RawQuery != "" {
			q, qErr := url.ParseQuery(parsed.RawQuery)
			if qErr != nil {
				parsed.RawQuery = "redacted=true"
			} else if q.Has("password") {
				q.Set("password", "REDACTED")
				parsed.RawQuery = q.Encode()
			}
		}
		return parsed.String()
	}
	// String-level fallback when url.Parse fails, such as on unescaped password characters.
	schemeIdx := strings.Index(trimmed, "://")
	if schemeIdx < 0 {
		return "postgres://<redacted>"
	}
	prefix := trimmed[:schemeIdx+3]
	rest := trimmed[schemeIdx+3:]
	if qIdx := strings.IndexByte(rest, '?'); qIdx >= 0 {
		rest = rest[:qIdx] + "?<redacted>"
	}
	if atIdx := strings.LastIndexByte(rest, '@'); atIdx >= 0 {
		return prefix + "REDACTED@" + rest[atIdx+1:]
	}
	return prefix + "<redacted>"
}

type Server struct {
	Listen                  string  `yaml:"listen"`
	PublicURL               string  `yaml:"public_url"`
	TrustedProxies          Proxies `yaml:"trusted_proxies"`
	Database                string  `yaml:"database"`
	Factory                 string  `yaml:"factory"`
	DefaultPipeline         string  `yaml:"default_pipeline"`
	RunTimeout              string  `yaml:"run_timeout"`
	QueueTimeout            string  `yaml:"queue_timeout"`
	RetentionDays           *int    `yaml:"retention_days"`
	OutputRetentionDays     *int    `yaml:"output_retention_days"`
	CheckpointRetentionDays *int    `yaml:"checkpoint_retention_days"`
	TLSCert                 string  `yaml:"tls_cert"`
	TLSKey                  string  `yaml:"tls_key"`
	runTimeout              time.Duration
	queueTimeout            time.Duration
	configDir               string
}

func (s Server) EffectiveDefaultPipeline() string {
	if value := strings.TrimSpace(s.DefaultPipeline); value != "" {
		return value
	}
	return defaultPipeline
}

func (s Server) RunDeadline() time.Duration { return s.runTimeout }

// QueueDeadline is the longest one run may wait for a runner before its job
// fails, for a pipeline whose queue_timeout does not say. Zero waits without
// limit, which is the default.
func (s Server) QueueDeadline() time.Duration { return s.queueTimeout }

func (s Server) EffectiveRetentionDays() int {
	if s.RetentionDays == nil {
		return DefaultRetentionDays
	}
	return *s.RetentionDays
}

func (s Server) BlobRetention() time.Duration {
	return time.Duration(s.EffectiveRetentionDays()) * 24 * time.Hour
}

func (s Server) EffectiveOutputRetentionDays() int {
	if s.OutputRetentionDays == nil {
		return DefaultOutputRetentionDays
	}
	return *s.OutputRetentionDays
}

func (s Server) OutputRetention() time.Duration {
	return time.Duration(s.EffectiveOutputRetentionDays()) * 24 * time.Hour
}

func (s Server) EffectiveCheckpointRetentionDays() int {
	if s.CheckpointRetentionDays == nil {
		return DefaultCheckpointRetentionDays
	}
	return *s.CheckpointRetentionDays
}

func (s Server) CheckpointRetention() time.Duration {
	return time.Duration(s.EffectiveCheckpointRetentionDays()) * 24 * time.Hour
}

type GitHub struct {
	Handle       string     `yaml:"handle"`
	Repositories []string   `yaml:"repositories"`
	App          *GitHubApp `yaml:"app"`
	// StewardRetries applies to a pipeline whose retry.checks_failed does not say. 0 disables PR
	// Steward for those pipelines.
	StewardRetries *int     `yaml:"steward_retries"`
	ReviewBots     []string `yaml:"review_bots"`
}

func (g GitHub) StewardRetryLimit() int {
	if g.StewardRetries == nil {
		return DefaultStewardRetries
	}
	return *g.StewardRetries
}

type GitHubApp struct {
	ID                int64    `yaml:"id"`
	PrivateKeyFile    string   `yaml:"private_key_file"`
	PrivateKeyCommand []string `yaml:"private_key_command"`
}

type Linear struct {
	AppUserID    string   `yaml:"app_user_id"`
	AllowedUsers []string `yaml:"allowed_users"`
	Pipeline     string   `yaml:"pipeline"`
	// Projects wins over the issue's team.
	Projects       map[string]string `yaml:"projects"`
	Teams          map[string]string `yaml:"teams"`
	MaxJobsPerHour int               `yaml:"max_jobs_per_hour"`
	PollInterval   string            `yaml:"poll_interval"`
	Poll           time.Duration     `yaml:"-"`
	// ClientID and ClientSecret take the place of Token when either is set.
	ClientID     string `yaml:"-"`
	ClientSecret string `yaml:"-"`
	Token        string `yaml:"-"`
}

func (l Linear) UsesClientCredentials() bool { return l.ClientID != "" }

func (l Linear) EffectivePipeline() string { return strings.TrimSpace(l.Pipeline) }

func (l Linear) Enabled() bool { return len(l.Projects) > 0 || len(l.Teams) > 0 }

func (l Linear) CheckCredentials() error {
	switch {
	case !l.Enabled():
		return nil
	case l.ClientID != "" && l.ClientSecret != "":
		return nil
	case l.ClientID != "" || l.ClientSecret != "":
		return fmt.Errorf("linear: set both %s and %s to the Jidoka app's client credentials", LinearClientIDEnv, LinearClientSecretEnv)
	case l.Token != "":
		return nil
	default:
		return fmt.Errorf("linear: set %s and %s to the Jidoka app's client credentials, or %s to an access token", LinearClientIDEnv, LinearClientSecretEnv, LinearTokenEnv)
	}
}

const (
	LinearClientIDEnv     = "LINEAR_CLIENT_ID"
	LinearClientSecretEnv = "LINEAR_CLIENT_SECRET"
	LinearTokenEnv        = "LINEAR_API_TOKEN"
	GitHubTokenEnv        = "GH_TOKEN"
	ReadTokenEnv          = "JIDOKA_READ_TOKEN"
)

const (
	defaultLinearJobsPerHour       = 20
	defaultLinearPoll              = time.Minute
	minLinearPoll                  = 10 * time.Second
	defaultGitHubIssuesLabel       = "jidoka"
	defaultGitHubIssuesPollSeconds = 60
	minGitHubIssuesPollSeconds     = 10
	defaultGitHubIssuesJobsPerHour = 10
)

type GitHubIssues struct {
	Label           string `yaml:"label"`
	InProgressLabel string `yaml:"in_progress_label"`
	// AllowedApps are account IDs, not logins.
	AllowedApps    []string `yaml:"allowed_apps"`
	Repositories   []string `yaml:"repositories"`
	Pipeline       string   `yaml:"pipeline"`
	PollSeconds    int      `yaml:"poll_seconds"`
	MaxJobsPerHour int      `yaml:"max_jobs_per_hour"`
	Token          string   `yaml:"-"`
}

func (g *GitHubIssues) Enabled() bool { return g != nil }

func (g GitHubIssues) EffectivePipeline() string { return strings.TrimSpace(g.Pipeline) }

func (g GitHubIssues) EffectiveLabel() string {
	if g.Label == "" {
		return defaultGitHubIssuesLabel
	}
	return g.Label
}

func (g GitHubIssues) PollInterval() time.Duration {
	if g.PollSeconds <= 0 {
		return defaultGitHubIssuesPollSeconds * time.Second
	}
	return time.Duration(g.PollSeconds) * time.Second
}

func (g GitHubIssues) EffectiveMaxJobsPerHour() int {
	if g.MaxJobsPerHour <= 0 {
		return defaultGitHubIssuesJobsPerHour
	}
	return g.MaxJobsPerHour
}

func (g *GitHubIssues) CheckCredentials(hasApp bool) error {
	if !g.Enabled() || hasApp {
		return nil
	}
	if g.Token != "" {
		return nil
	}
	return fmt.Errorf("github_issues: configure github.app or set %s in the environment", GitHubTokenEnv)
}

const (
	GitHubOAuthClientIDEnv     = "GITHUB_OAUTH_CLIENT_ID"
	GitHubOAuthClientSecretEnv = "GITHUB_OAUTH_CLIENT_SECRET"
	BootstrapAdminEnv          = "JIDOKA_BOOTSTRAP_ADMIN"
)

type AuthGitHub struct {
	Enabled      bool   `yaml:"enabled"`
	ClientID     string `yaml:"-"`
	ClientSecret string `yaml:"-"`
}

type Auth struct {
	// DisableTokenSignin disables quickstart token sign-in (IdentityService.SignIn).
	// Defaults to true when auth.github.enabled is true, and false otherwise.
	DisableTokenSignin   *bool `yaml:"disable_token_signin"`
	AllowTokenOnlyPublic bool  `yaml:"allow_token_only_public"`
	// BootstrapAdmin names the one-time initial admin by GitHub user ID, as
	// "github-id:<id>". A login can change hands, and an ID never does.
	// JIDOKA_BOOTSTRAP_ADMIN overrides the YAML value when set.
	BootstrapAdmin string      `yaml:"bootstrap_admin"`
	GitHub         AuthGitHub  `yaml:"github"`
	Proxy          ProxySignIn `yaml:"proxy"`
}

func (a Auth) TokenSigninEnabled() bool {
	if a.DisableTokenSignin != nil {
		return !*a.DisableTokenSignin
	}
	return !a.GitHub.Enabled
}

func (a Auth) CheckCredentials() error {
	if !a.GitHub.Enabled {
		return nil
	}
	if a.GitHub.ClientID == "" || a.GitHub.ClientSecret == "" {
		return fmt.Errorf("auth.github: set both %s and %s when auth.github.enabled is true", GitHubOAuthClientIDEnv, GitHubOAuthClientSecretEnv)
	}
	return nil
}

type Notify struct {
	Webhook string `yaml:"webhook"`
}

type Config struct {
	Server       Server             `yaml:"server"`
	Auth         Auth               `yaml:"auth"`
	GitHub       GitHub             `yaml:"github"`
	GitHubIssues *GitHubIssues      `yaml:"github_issues"`
	Linear       Linear             `yaml:"linear"`
	Notify       Notify             `yaml:"notify"`
	Telemetry    Telemetry          `yaml:"telemetry"`
	Forges       []Forge            `yaml:"forges"`
	Projects     map[string]Project `yaml:"projects"`
	path         string
}

func (c Config) Path() string { return c.path }

func LoadConfig(path string) (Config, error) {
	if path == "" {
		defaultPath, err := defaultConfigPath("config.yaml")
		if err != nil {
			return Config{}, err
		}
		path = defaultPath
	}
	absPath, err := filepath.Abs(path)
	if err != nil {
		return Config{}, fmt.Errorf("resolve Jidoka config: %w", err)
	}
	jidokaConfig := Config{path: absPath}
	if err := decodeFile(absPath, &jidokaConfig); err != nil {
		return Config{}, err
	}
	jidokaConfig.Server.configDir = filepath.Dir(absPath)
	jidokaConfig.Server, err = applyServerDefaults(jidokaConfig.Server, os.Getenv)
	if err != nil {
		return Config{}, err
	}
	jidokaConfig.Auth, err = applyAuthDefaults(jidokaConfig.Auth, os.Getenv)
	if err != nil {
		return Config{}, err
	}
	if err := applyGitHubDefaults(jidokaConfig.GitHub, jidokaConfig.Server.configDir); err != nil {
		return Config{}, err
	}
	jidokaConfig.Forges, err = applyForgeDefaults(jidokaConfig.Forges, os.Getenv)
	if err != nil {
		return Config{}, err
	}
	if jidokaConfig.Projects, err = checkProjects(jidokaConfig.Projects, jidokaConfig.Repositories()); err != nil {
		return Config{}, err
	}
	if jidokaConfig.GitHubIssues.Enabled() {
		*jidokaConfig.GitHubIssues, err = applyGitHubIssuesDefaults(*jidokaConfig.GitHubIssues, jidokaConfig.GitHub, os.Getenv)
	}
	if err != nil {
		return Config{}, err
	}
	jidokaConfig.Linear, err = applyLinearDefaults(jidokaConfig.Linear, os.Getenv)
	if err != nil {
		return Config{}, err
	}
	jidokaConfig.Notify, err = applyNotifyDefaults(jidokaConfig.Notify, os.Getenv)
	if err != nil {
		return Config{}, err
	}
	if jidokaConfig.Telemetry, err = checkTelemetry(jidokaConfig.Telemetry, jidokaConfig.Server.Listen, os.Getenv); err != nil {
		return Config{}, err
	}
	return jidokaConfig, nil
}

func decodeFile(path string, target any) error {
	body, err := readBoundedFile(path, maxConfigBytes)
	if err != nil {
		return fmt.Errorf("read config %q: %w", path, err)
	}
	return DecodeStrict(path, body, target)
}

var unknownField = regexp.MustCompile(`^line (\d+): field (\S+) not found in type`)

func DecodeStrict(path string, body []byte, target any) error {
	decoder := yaml.NewDecoder(bytes.NewReader(body))
	decoder.KnownFields(true)
	err := decoder.Decode(target)
	if errors.Is(err, io.EOF) {
		return nil
	}
	var typeError *yaml.TypeError
	if errors.As(err, &typeError) {
		problems := make([]string, 0, len(typeError.Errors))
		for _, problem := range typeError.Errors {
			if match := unknownField.FindStringSubmatch(problem); match != nil {
				problem = fmt.Sprintf("unknown key %s on line %s", match[2], match[1])
			}
			problems = append(problems, problem)
		}
		return fmt.Errorf("parse config %q: %s", path, strings.Join(problems, "; "))
	}
	if err != nil {
		return fmt.Errorf("parse config %q: %w", path, err)
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		return fmt.Errorf("parse config %q: only one YAML document is allowed", path)
	}
	return nil
}

// ParseTimeout refuses less than a second, because a run request carries whole
// milliseconds, where 0 means no timeout or no time left.
func ParseTimeout(field, value string) (time.Duration, error) {
	timeout, err := time.ParseDuration(value)
	if err != nil || timeout < time.Second {
		return 0, fmt.Errorf("%s must be a duration of 1s or more, such as 30m, not %q", field, value)
	}
	return timeout, nil
}

func applyServerDefaults(server Server, getenv func(string) string) (Server, error) {
	server, err := applyReach(server, getenv)
	if err != nil {
		return Server{}, err
	}
	server.Listen = strings.TrimSpace(server.Listen)
	if server.Listen == "" {
		server.Listen = defaultListen
	}
	server.DefaultPipeline = strings.TrimSpace(server.DefaultPipeline)
	if server.DefaultPipeline == "" {
		server.DefaultPipeline = defaultPipeline
	}
	server.runTimeout = defaultRunTimeout
	if server.RunTimeout != "" {
		timeout, err := ParseTimeout("server.run_timeout", server.RunTimeout)
		if err != nil {
			return Server{}, err
		}
		server.runTimeout = timeout
	}
	if server.QueueTimeout != "" {
		timeout, err := ParseTimeout("server.queue_timeout", server.QueueTimeout)
		if err != nil {
			return Server{}, err
		}
		server.queueTimeout = timeout
	}
	if server.RetentionDays != nil {
		if *server.RetentionDays < 1 || *server.RetentionDays > MaxRetentionDays {
			return Server{}, fmt.Errorf("server.retention_days must be between 1 and %d", MaxRetentionDays)
		}
	}
	if server.OutputRetentionDays != nil {
		if *server.OutputRetentionDays < 1 || *server.OutputRetentionDays > MaxRetentionDays {
			return Server{}, fmt.Errorf("server.output_retention_days must be between 1 and %d", MaxRetentionDays)
		}
	}
	if server.CheckpointRetentionDays != nil {
		if *server.CheckpointRetentionDays < 1 || *server.CheckpointRetentionDays > MaxRetentionDays {
			return Server{}, fmt.Errorf("server.checkpoint_retention_days must be between 1 and %d", MaxRetentionDays)
		}
	}
	if (server.TLSCert == "") != (server.TLSKey == "") {
		return Server{}, errors.New("tls_cert and tls_key must be set together")
	}
	if getenv != nil {
		if envDB := strings.TrimSpace(getenv(DatabaseURLEnv)); envDB != "" {
			server.Database = envDB
		}
	}
	if server.Database == "" {
		server.Database = filepath.FromSlash(defaultDatabase)
	}
	if server.Factory == "" {
		server.Factory = defaultFactoryDir
	}
	for _, path := range []*string{&server.Database, &server.Factory, &server.TLSCert, &server.TLSKey} {
		if *path == "" {
			continue
		}
		if path == &server.Database && IsPostgresURL(*path) {
			continue
		}
		*path, err = resolveConfigPath(*path, server.configDir)
		if err != nil {
			return Server{}, err
		}
	}
	return server, nil
}

func applyAuthDefaults(auth Auth, getenv func(string) string) (Auth, error) {
	// Read OAuth credentials from env here, checked by Auth.CheckCredentials
	// when the control plane starts (so CLI commands work without secrets set).
	auth.GitHub.ClientID = strings.TrimSpace(getenv(GitHubOAuthClientIDEnv))
	auth.GitHub.ClientSecret = strings.TrimSpace(getenv(GitHubOAuthClientSecretEnv))
	auth, err := signInFromEnv(auth, getenv)
	if err != nil {
		return Auth{}, err
	}

	if envBootstrap := strings.TrimSpace(getenv(BootstrapAdminEnv)); envBootstrap != "" {
		auth.BootstrapAdmin = envBootstrap
	} else {
		auth.BootstrapAdmin = strings.TrimSpace(auth.BootstrapAdmin)
	}
	if auth.BootstrapAdmin != "" {
		id, ok := strings.CutPrefix(strings.ToLower(auth.BootstrapAdmin), "github-id:")
		if id = strings.TrimSpace(id); !ok || !isUserID(id) {
			return Auth{}, errors.New(`auth.bootstrap_admin must be "github-id:<your GitHub user ID>"; "gh api users/<login> --jq .id" prints the ID`)
		}
		auth.BootstrapAdmin = "github-id:" + id
	}
	return auth, nil
}

// A person keeps their user ID when they change their login, and nobody else ever gets it, so
// Jidoka names people by it.
func isUserID(id string) bool {
	number, err := strconv.ParseUint(id, 10, 64)
	return err == nil && number > 0 && strconv.FormatUint(number, 10) == id
}

func applyGitHubIssuesDefaults(ghIssues GitHubIssues, github GitHub, getenv func(string) string) (GitHubIssues, error) {
	apps := make([]string, 0, len(ghIssues.AllowedApps))
	for _, app := range ghIssues.AllowedApps {
		app = strings.TrimSpace(app)
		if !isUserID(app) {
			return GitHubIssues{}, fmt.Errorf("github_issues: allowed_apps lists %q, which is not the account ID of one app; \"gh api 'users/<app>[bot]' --jq .id\" prints one", app)
		}
		apps = append(apps, app)
	}
	ghIssues.AllowedApps = apps

	ghIssues.Label = strings.TrimSpace(ghIssues.Label)
	if ghIssues.Label == "" {
		ghIssues.Label = defaultGitHubIssuesLabel
	}
	ghIssues.InProgressLabel = strings.TrimSpace(ghIssues.InProgressLabel)
	if ghIssues.InProgressLabel != "" && strings.EqualFold(ghIssues.InProgressLabel, ghIssues.Label) {
		return GitHubIssues{}, errors.New("github_issues: in_progress_label must differ from label")
	}
	ghIssues.Pipeline = strings.TrimSpace(ghIssues.Pipeline)

	if ghIssues.PollSeconds < 0 {
		return GitHubIssues{}, fmt.Errorf("github_issues: poll_seconds must be at least %d", minGitHubIssuesPollSeconds)
	}
	if ghIssues.PollSeconds == 0 {
		ghIssues.PollSeconds = defaultGitHubIssuesPollSeconds
	} else if ghIssues.PollSeconds < minGitHubIssuesPollSeconds {
		return GitHubIssues{}, fmt.Errorf("github_issues: poll_seconds must be at least %d", minGitHubIssuesPollSeconds)
	}

	if ghIssues.MaxJobsPerHour < 0 {
		return GitHubIssues{}, errors.New("github_issues: max_jobs_per_hour must be positive")
	}
	if ghIssues.MaxJobsPerHour == 0 {
		ghIssues.MaxJobsPerHour = defaultGitHubIssuesJobsPerHour
	}

	if len(ghIssues.Repositories) > 0 {
		repos := make([]string, 0, len(ghIssues.Repositories))
		for _, repo := range ghIssues.Repositories {
			repo = strings.TrimSpace(repo)
			if _, err := forge.ParseGitHubRepo(repo); err != nil {
				return GitHubIssues{}, fmt.Errorf("github_issues.repositories: invalid repository %q", repo)
			}
			canonical := ""
			for _, listed := range github.Repositories {
				if strings.EqualFold(listed, repo) {
					canonical = listed
					break
				}
			}
			if canonical == "" {
				return GitHubIssues{}, fmt.Errorf("github_issues.repositories: %s must also be listed in github.repositories", repo)
			}
			dup := false
			for _, seen := range repos {
				if strings.EqualFold(seen, canonical) {
					dup = true
					break
				}
			}
			if !dup {
				repos = append(repos, canonical)
			}
		}
		ghIssues.Repositories = repos
	} else {
		if len(github.Repositories) == 0 {
			return GitHubIssues{}, errors.New("github_issues: set at least one repository in github.repositories")
		}
		ghIssues.Repositories = nil
	}

	if getenv != nil {
		ghIssues.Token = strings.TrimSpace(getenv(GitHubTokenEnv))
		if ghIssues.Token == "" {
			ghIssues.Token = strings.TrimSpace(getenv("GITHUB_TOKEN"))
		}
	}
	return ghIssues, nil
}

func applyLinearDefaults(linear Linear, getenv func(string) string) (Linear, error) {
	linear.Pipeline = strings.TrimSpace(linear.Pipeline)
	if !linear.Enabled() {
		if linear.AppUserID != "" || linear.Pipeline != "" || len(linear.AllowedUsers) > 0 {
			return Linear{}, errors.New("linear: set projects or teams to take work from Linear, or remove the linear section")
		}
		return linear, nil
	}
	// The credentials are read here and checked by CheckCredentials when the
	// control plane starts. Commands that only open the database, such as
	// token create, run in shells that do not have them.
	linear.ClientID = strings.TrimSpace(getenv(LinearClientIDEnv))
	linear.ClientSecret = strings.TrimSpace(getenv(LinearClientSecretEnv))
	if linear.ClientID == "" && linear.ClientSecret == "" {
		linear.Token = strings.TrimSpace(getenv(LinearTokenEnv))
	}
	linear.Poll = defaultLinearPoll
	if linear.PollInterval != "" {
		poll, err := time.ParseDuration(linear.PollInterval)
		if err != nil || poll < minLinearPoll {
			return Linear{}, fmt.Errorf("linear: poll_interval must be a duration of at least %s, such as 60s", minLinearPoll)
		}
		linear.Poll = poll
	}
	linear.AppUserID = strings.TrimSpace(linear.AppUserID)
	if linear.AppUserID == "" {
		return Linear{}, errors.New("linear: set app_user_id to the Jidoka app's Linear user, so only issues assigned to it start jobs")
	}
	allowed := linear.AllowedUsers[:0:0]
	for _, user := range linear.AllowedUsers {
		if user = strings.TrimSpace(user); user != "" {
			allowed = append(allowed, user)
		}
	}
	if len(allowed) == 0 {
		return Linear{}, errors.New("linear: list the Linear user IDs allowed to assign work in allowed_users")
	}
	linear.AllowedUsers = allowed
	for project, repository := range linear.Projects {
		if strings.TrimSpace(project) == "" || strings.TrimSpace(repository) == "" {
			return Linear{}, errors.New("linear: each project needs a name or ID and a repository")
		}
	}
	for team, repository := range linear.Teams {
		if strings.TrimSpace(team) == "" || strings.TrimSpace(repository) == "" {
			return Linear{}, errors.New("linear: each team needs a key and a repository")
		}
	}
	if linear.MaxJobsPerHour < 0 {
		return Linear{}, errors.New("linear: max_jobs_per_hour must be positive")
	}
	if linear.MaxJobsPerHour == 0 {
		linear.MaxJobsPerHour = defaultLinearJobsPerHour
	}
	return linear, nil
}

func applyNotifyDefaults(notify Notify, getenv func(string) string) (Notify, error) {
	if getenv != nil {
		if envWebhook := strings.TrimSpace(getenv(NotifyWebhookEnv)); envWebhook != "" {
			notify.Webhook = envWebhook
		}
	}
	notify.Webhook = strings.TrimSpace(notify.Webhook)
	if notify.Webhook == "" {
		return notify, nil
	}
	if err := checkHTTPURL(notify.Webhook); err != nil {
		return Notify{}, fmt.Errorf("notify.webhook %w", err)
	}
	return notify, nil
}

func applyGitHubDefaults(github GitHub, base string) error {
	if github.StewardRetries != nil {
		if *github.StewardRetries < 0 || *github.StewardRetries > MaxStewardRetries {
			return fmt.Errorf("github.steward_retries must be between 0 and %d", MaxStewardRetries)
		}
	}
	if err := checkReviewBots(github.ReviewBots, github.Handle); err != nil {
		return fmt.Errorf("github.review_bots: %w", err)
	}
	return applyAppDefaults(github.App, base)
}

func applyAppDefaults(app *GitHubApp, base string) error {
	if app == nil {
		return nil
	}
	if app.ID <= 0 {
		return errors.New("github.app.id is required: the App ID from the app's settings page")
	}
	if len(app.PrivateKeyCommand) > 0 {
		if app.PrivateKeyFile != "" {
			return errors.New("github.app.private_key_file and github.app.private_key_command cannot both be set")
		}
		if strings.TrimSpace(app.PrivateKeyCommand[0]) == "" {
			return errors.New("github.app.private_key_command must start with the name of a program")
		}
		return nil
	}
	if app.PrivateKeyFile == "" {
		return errors.New("github.app.private_key_file or github.app.private_key_command is required: the path to the app's private key, or a command that prints it")
	}
	path, err := resolveConfigPath(app.PrivateKeyFile, base)
	if err != nil {
		return err
	}
	app.PrivateKeyFile = path
	return nil
}

func resolveConfigPath(path, base string) (string, error) {
	path, err := expandHome(path)
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(path) && base != "" {
		path = filepath.Join(base, path)
	}
	absPath, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return filepath.Clean(absPath), nil
}

func readToken(path string) (string, error) {
	body, err := readBoundedFile(path, maxTokenBytes)
	if err != nil {
		return "", fmt.Errorf("read token file %q: %w", path, err)
	}
	token := strings.TrimSpace(string(body))
	if token == "" {
		return "", fmt.Errorf("token file %q is empty", path)
	}
	return token, nil
}

func defaultConfigPath(name string) (string, error) {
	path, err := filepath.Abs(name)
	if err != nil {
		return "", fmt.Errorf("resolve %s: %w", name, err)
	}
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("no %s in %s. Run Jidoka from the directory that holds its configuration, create one there with jidoka init, or pass --config", name, filepath.Dir(path))
	}
	return path, nil
}

func expandHome(path string) (string, error) {
	if path == "~" || strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("find user home directory: %w", err)
		}
		if path == "~" {
			return home, nil
		}
		return filepath.Join(home, filepath.FromSlash(strings.TrimPrefix(path, "~/"))), nil
	}
	return path, nil
}

func readBoundedFile(path string, limit int64) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	body, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > limit {
		return nil, fmt.Errorf("file exceeds %d bytes", limit)
	}
	return body, nil
}
