package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/LeonBerner/tsune/internal/database/dsn"
	"github.com/LeonBerner/tsune/internal/factory"
	"github.com/LeonBerner/tsune/internal/forge"
	"github.com/LeonBerner/tsune/internal/strictyaml"
)

const (
	defaultListen     = "127.0.0.1:7331"
	defaultPipeline   = "default"
	defaultRunTimeout = 60 * time.Minute
	StateDir          = "state"
	defaultDatabase   = StateDir + "/jobs.db"
	FactoryDir        = "factory"

	DefaultStewardRetries          = 2
	DefaultRetentionDays           = 30
	DefaultOutputRetentionDays     = 7
	DefaultCheckpointRetentionDays = 7
	MaxRetentionDays               = 3650

	// DatabaseURLEnv holds a PostgreSQL connection URL or a SQLite file path.
	DatabaseURLEnv   = "DATABASE_URL"
	NotifyWebhookEnv = "NOTIFY_WEBHOOK_URL"
)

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
	factoryNamed            bool
}

func (s Server) EffectiveDefaultPipeline() string {
	if value := strings.TrimSpace(s.DefaultPipeline); value != "" {
		return value
	}
	return defaultPipeline
}

func (s Server) FactoryFolder() factory.Folder {
	if !s.factoryNamed {
		return factory.Folder{Path: s.Factory}
	}
	return factory.Folder{Path: s.Factory, NamedBy: "server.factory"}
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
	handleFrom     string
	cliToken       string
}

// WithLogin names the account by the login of the token from source, when no setting names it.
func (c Config) WithLogin(login, source string) (Config, error) {
	c.GitHub.Handle, c.GitHub.handleFrom = login, source
	return c, checkOwnReviewBots(c.GitHub)
}

// HandleFrom names what gave the handle: GitHubHandleSetting, GitHubHandleEnv or the source of the token.
func (g GitHub) HandleFrom() string { return g.handleFrom }

// GitHubCLI is the source of a token that the person let Tsune take from the login of the GitHub CLI.
const GitHubCLI = "the GitHub CLI"

// WithGitHubCLI gives the token of the login of the GitHub CLI to a server that has no other token.
func (c Config) WithGitHubCLI(token string) Config {
	c.GitHub.cliToken = token
	return c
}

// Token is the token for github.com with what gave it: the name of a variable, or GitHubCLI.
func (g GitHub) Token(getenv func(string) string) (token, from string) {
	if variable := forge.GitHubTokenVariable(getenv); variable != "" {
		return forge.GitHubToken(getenv), variable
	}
	if g.cliToken != "" {
		return g.cliToken, GitHubCLI
	}
	return "", ""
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
		return fmt.Errorf("linear: set both %s and %s to the Tsune app's client credentials", LinearClientIDEnv, LinearClientSecretEnv)
	case l.Token != "":
		return nil
	default:
		return fmt.Errorf("linear: set %s and %s to the Tsune app's client credentials, or %s to an access token", LinearClientIDEnv, LinearClientSecretEnv, LinearTokenEnv)
	}
}

const (
	LinearClientIDEnv     = "LINEAR_CLIENT_ID"
	LinearClientSecretEnv = "LINEAR_CLIENT_SECRET"
	LinearTokenEnv        = "LINEAR_API_TOKEN"
)

const (
	defaultLinearJobsPerHour       = 20
	defaultLinearPoll              = time.Minute
	minLinearPoll                  = 10 * time.Second
	defaultGitHubIssuesLabel       = "tsune"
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
	return fmt.Errorf("github_issues: configure github.app or set %s in the environment", forge.GitHubTokenEnv)
}

const (
	GitHubOAuthClientIDEnv     = "GITHUB_OAUTH_CLIENT_ID"
	GitHubOAuthClientSecretEnv = "GITHUB_OAUTH_CLIENT_SECRET"
	BootstrapAdminEnv          = "TSUNE_BOOTSTRAP_ADMIN"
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
	// TSUNE_BOOTSTRAP_ADMIN overrides the YAML value when set.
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
	Server       Server                             `yaml:"server"`
	Auth         Auth                               `yaml:"auth"`
	GitHub       GitHub                             `yaml:"github"`
	GitHubIssues *GitHubIssues                      `yaml:"github_issues"`
	Linear       Linear                             `yaml:"linear"`
	Notify       Notify                             `yaml:"notify"`
	Telemetry    Telemetry                          `yaml:"telemetry"`
	Forges       []Forge                            `yaml:"forges"`
	Projects     map[string]factory.ProjectSettings `yaml:"projects"`
	path         string
	optional     bool
}

func (c Config) Path() string { return c.path }

func LoadConfig(path string) (Config, error) { return load(path, false) }

// LoadOptional gives the defaults when the file does not exist.
func LoadOptional(path string) (Config, error) { return load(path, true) }

// LoadAgain reads the file as it is now, by the rule that c was read by. The token of the GitHub CLI
// stays, because the person said yes for as long as the server runs.
func (c Config) LoadAgain() (Config, error) {
	next, err := load(c.path, c.optional)
	if err != nil {
		return Config{}, err
	}
	return next.WithGitHubCLI(c.GitHub.cliToken), nil
}

func load(path string, optional bool) (Config, error) {
	absPath, err := filepath.Abs(path)
	if err != nil {
		return Config{}, fmt.Errorf("resolve Tsune config: %w", err)
	}
	tsuneConfig := Config{path: absPath, optional: optional}
	decode := strictyaml.DecodeFile
	if optional {
		decode = strictyaml.DecodeOptionalFile
	}
	if err := decode(absPath, &tsuneConfig); err != nil {
		return Config{}, err
	}
	tsuneConfig.Server.configDir = filepath.Dir(absPath)
	tsuneConfig.Server, err = applyServerDefaults(tsuneConfig.Server, os.Getenv)
	if err != nil {
		return Config{}, err
	}
	tsuneConfig.Auth, err = applyAuthDefaults(tsuneConfig.Auth, os.Getenv)
	if err != nil {
		return Config{}, err
	}
	if handle := strings.TrimSpace(os.Getenv(GitHubHandleEnv)); handle != "" {
		tsuneConfig.GitHub.Handle, tsuneConfig.GitHub.handleFrom = handle, GitHubHandleEnv
	} else if tsuneConfig.GitHub.Handle != "" {
		tsuneConfig.GitHub.handleFrom = GitHubHandleSetting
	}
	if err := applyGitHubDefaults(tsuneConfig.GitHub, tsuneConfig.Server.configDir); err != nil {
		return Config{}, err
	}
	tsuneConfig.Forges, err = applyForgeDefaults(tsuneConfig.Forges, os.Getenv)
	if err != nil {
		return Config{}, err
	}
	if tsuneConfig.Projects, err = checkProjects(tsuneConfig.Projects, tsuneConfig.Repositories()); err != nil {
		return Config{}, err
	}
	if tsuneConfig.GitHubIssues.Enabled() {
		*tsuneConfig.GitHubIssues, err = applyGitHubIssuesDefaults(*tsuneConfig.GitHubIssues, tsuneConfig.GitHub, os.Getenv)
	}
	if err != nil {
		return Config{}, err
	}
	tsuneConfig.Linear, err = applyLinearDefaults(tsuneConfig.Linear, os.Getenv)
	if err != nil {
		return Config{}, err
	}
	tsuneConfig.Notify, err = applyNotifyDefaults(tsuneConfig.Notify, os.Getenv)
	if err != nil {
		return Config{}, err
	}
	if tsuneConfig.Telemetry, err = checkTelemetry(tsuneConfig.Telemetry, tsuneConfig.Server.Listen, os.Getenv); err != nil {
		return Config{}, err
	}
	return tsuneConfig, nil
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
		timeout, err := factory.ParseTimeout("server.run_timeout", server.RunTimeout)
		if err != nil {
			return Server{}, err
		}
		server.runTimeout = timeout
	}
	if server.QueueTimeout != "" {
		timeout, err := factory.ParseTimeout("server.queue_timeout", server.QueueTimeout)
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
	server.factoryNamed = server.Factory != ""
	if !server.factoryNamed {
		server.Factory = FactoryDir
	}
	for _, path := range []*string{&server.Database, &server.Factory, &server.TLSCert, &server.TLSKey} {
		if *path == "" {
			continue
		}
		if path == &server.Database && dsn.IsPostgres(*path) {
			continue
		}
		*path, err = strictyaml.Path(*path, server.configDir)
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
// Tsune names people by it.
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
		ghIssues.Token = forge.GitHubToken(getenv)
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
		return Linear{}, errors.New("linear: set app_user_id to the Tsune app's Linear user, so only issues assigned to it start jobs")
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
	if github.Handle != "" && !forge.ValidLogin(github.Handle) {
		return fmt.Errorf("%s is %q, which is not a login. Commits would get this name, so set it to the login of the account", github.handleFrom, github.Handle)
	}
	if github.StewardRetries != nil {
		if *github.StewardRetries < 0 || *github.StewardRetries > factory.MaxRetries {
			return fmt.Errorf("github.steward_retries must be between 0 and %d", factory.MaxRetries)
		}
	}
	if err := checkOwnReviewBots(github); err != nil {
		return err
	}
	return applyAppDefaults(github.App, base)
}

func checkOwnReviewBots(github GitHub) error {
	if err := checkReviewBots(github.ReviewBots, github.Handle); err != nil {
		return fmt.Errorf("github.review_bots: %w", err)
	}
	return nil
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
	path, err := strictyaml.Path(app.PrivateKeyFile, base)
	if err != nil {
		return err
	}
	app.PrivateKeyFile = path
	return nil
}
