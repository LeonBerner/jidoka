package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	jidokaexamples "github.com/LeonBerner/jidoka/examples"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/identity"
	"github.com/spf13/cobra"
	"go.yaml.in/yaml/v3"
)

const (
	starterFactory  = "factory"
	runnerTokenFile = config.StateDir + "/runner.token"
	localRunnerName = "local"
	gitignoreFile   = ".gitignore"
	gitignoreEntry  = "/" + config.StateDir + "/"
)

var (
	initialFiles = []string{
		"config.yaml",
		"runner.yaml",
	}
	initHandlePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,99}$`)
)

type initOptions struct {
	repos     []string
	handle    string
	listen    string
	publicURL string
	login     bool
	sandbox   bool
}

func newInitCommand(options *commandOptions) *cobra.Command {
	var initOpts initOptions
	command := &cobra.Command{
		Use:   "init [directory]",
		Short: "Create the default Jidoka configuration in a directory, the current one by default",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			directory := "."
			if len(args) == 1 {
				directory = args[0]
			}
			validated, err := validateInitOptions(initOpts, command.Flags().Changed("handle"))
			if err != nil {
				return err
			}
			return initializeJidoka(command.Context(), directory, validated, options.stdout)
		},
	}
	command.Flags().StringSliceVar(&initOpts.repos, "repo", nil, "GitHub repository to allow, as owner/name (repeatable)")
	command.Flags().StringVar(&initOpts.handle, "handle", "", "GitHub login that commits and comments are made under")
	command.Flags().StringVar(&initOpts.listen, "listen", "", "address the control plane listens on, as host:port (default 127.0.0.1:7331)")
	command.Flags().StringVar(&initOpts.publicURL, "public-url", "", "URL people and runners reach the control plane at, such as https://jidoka.example.com")
	command.Flags().BoolVar(&initOpts.login, "login", false, "configure runner.yaml with credentials: [] and login: true to use this machine's CLI logins (with the sandbox, copied into each run's private home)")
	command.Flags().BoolVar(&initOpts.sandbox, "sandbox", false, "configure runner.yaml to run every step in the sandbox: Seatbelt on macOS, bubblewrap on Linux")
	return command
}

func validateInitOptions(opts initOptions, handleChanged bool) (initOptions, error) {
	cleaned := initOptions{login: opts.login, sandbox: opts.sandbox}
	if opts.listen != "" {
		_, port, err := net.SplitHostPort(opts.listen)
		if number, portErr := strconv.Atoi(port); err != nil || portErr != nil || number < 1 || number > 65535 {
			return initOptions{}, fmt.Errorf("invalid --listen %q: expected host:port, such as 0.0.0.0:7331", opts.listen)
		}
		cleaned.listen = opts.listen
	}
	if opts.publicURL != "" {
		parsed, err := url.Parse(opts.publicURL)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return initOptions{}, fmt.Errorf("invalid --public-url %q: expected an http or https URL", opts.publicURL)
		}
		cleaned.publicURL = opts.publicURL
	}
	handle := strings.TrimSpace(opts.handle)
	if handleChanged || handle != "" {
		if !initHandlePattern.MatchString(handle) {
			return initOptions{}, fmt.Errorf("invalid --handle %q: expected a GitHub login", opts.handle)
		}
		cleaned.handle = handle
	}
	if len(opts.repos) > 0 {
		repos := make([]string, 0, len(opts.repos))
		for _, raw := range opts.repos {
			ref, err := forge.ParseRepo(raw)
			if err != nil || ref.Host != forge.GitHubHost {
				return initOptions{}, fmt.Errorf("invalid --repo %q: expected owner/name", raw)
			}
			repo := ref.String()
			if slices.ContainsFunc(repos, func(existing string) bool { return strings.EqualFold(existing, repo) }) {
				continue
			}
			repos = append(repos, repo)
		}
		cleaned.repos = repos
	}
	return cleaned, nil
}

// initializeJidoka writes the configuration and factory, which belong in
// git, and the state directory, which does not.
func initializeJidoka(ctx context.Context, rawDirectory string, initOpts initOptions, output io.Writer) error {
	directory, err := filepath.Abs(rawDirectory)
	if err != nil {
		return fmt.Errorf("resolve %s: %w", rawDirectory, err)
	}
	if err := os.MkdirAll(directory, 0o755); err != nil {
		return fmt.Errorf("create directory %s: %w", directory, err)
	}
	if err := ensureStateDirectory(filepath.Join(directory, config.StateDir), output); err != nil {
		return err
	}
	if err := ignoreStateDirectory(directory, output); err != nil {
		return err
	}

	for _, name := range initialFiles {
		body, err := jidokaexamples.Files.ReadFile(name)
		if err != nil {
			return fmt.Errorf("read default %s: %w", name, err)
		}
		body, err = customizeInitialFile(name, body, initOpts)
		if err != nil {
			return err
		}
		if err := installFile(directory, name, body, output); err != nil {
			return err
		}
	}
	if err := installFactory(directory, output); err != nil {
		return err
	}
	if err := installRunnerToken(ctx, directory, output); err != nil {
		return err
	}
	fmt.Fprintf(output, "Jidoka configuration is ready in %s\n", directory)
	fmt.Fprintf(output, "Commit config.yaml, runner.yaml and factory/. %s/ holds the database and tokens and stays out of git.\n", config.StateDir)
	printInitNextSteps(output, rawDirectory, initOpts)
	return nil
}

func customizeInitialFile(name string, body []byte, opts initOptions) ([]byte, error) {
	switch name {
	case "config.yaml":
		return customizeInitConfig(body, opts)
	case "runner.yaml":
		return customizeInitRunner(body, opts)
	default:
		return body, nil
	}
}

func customizeInitConfig(body []byte, opts initOptions) ([]byte, error) {
	for _, setting := range []struct{ placeholder, key, value string }{
		{"\n  listen: 127.0.0.1:7331\n", "listen", opts.listen},
		{"\n  # public_url: https://jidoka.example.com\n", "public_url", opts.publicURL},
	} {
		if setting.value == "" {
			continue
		}
		if !bytes.Contains(body, []byte(setting.placeholder)) {
			return nil, fmt.Errorf("customize config.yaml: default server.%s placeholder not found", setting.key)
		}
		// Marshal quotes a value YAML would read otherwise, such as [::]:7331.
		value, err := yaml.Marshal(setting.value)
		if err != nil {
			return nil, err
		}
		body = bytes.Replace(body, []byte(setting.placeholder), []byte("\n  "+setting.key+": "+strings.TrimSpace(string(value))+"\n"), 1)
	}
	if opts.handle != "" {
		target := []byte("\n  handle: jidoka-bot\n")
		if !bytes.Contains(body, target) {
			return nil, errors.New("customize config.yaml: default github.handle placeholder not found")
		}
		body = bytes.Replace(body, target, []byte("\n  handle: "+opts.handle+"\n"), 1)
	}
	if len(opts.repos) > 0 {
		target := []byte("\n  repositories: []\n")
		if !bytes.Contains(body, target) {
			return nil, errors.New("customize config.yaml: default github.repositories placeholder not found")
		}
		body = bytes.Replace(body, target, []byte("\n  repositories: ["+strings.Join(opts.repos, ", ")+"]\n"), 1)
	}
	return body, nil
}

func customizeInitRunner(body []byte, opts initOptions) ([]byte, error) {
	if opts.sandbox {
		target := []byte("\n# sandbox:\n#   enabled: true\n")
		if !bytes.Contains(body, target) {
			return nil, errors.New("customize runner.yaml: default sandbox placeholder not found")
		}
		body = bytes.Replace(body, target, []byte("\nsandbox:\n  enabled: true\n"), 1)
	}
	if !opts.login {
		return body, nil
	}
	credentials := []byte("\ncredentials:\n  - name: ANTHROPIC_API_KEY\n    hosts: [api.anthropic.com]\n")
	if !bytes.Contains(body, credentials) {
		return nil, errors.New("customize runner.yaml: default credentials not found")
	}
	body = bytes.Replace(body, credentials, []byte("\ncredentials: []\n"), 1)
	loginTarget := []byte("\n# login: true\n")
	if !bytes.Contains(body, loginTarget) {
		return nil, errors.New("customize runner.yaml: default login placeholder not found")
	}
	body = bytes.Replace(body, loginTarget, []byte("\nlogin: true\n"), 1)
	return body, nil
}

func printInitNextSteps(output io.Writer, rawDirectory string, opts initOptions) {
	fmt.Fprintln(output, "\nNext steps:")
	step := 1
	if rawDirectory != "." {
		target := rawDirectory
		if strings.ContainsAny(target, " \t'\"\\") {
			target = fmt.Sprintf("%q", target)
		}
		fmt.Fprintf(output, "  %d. Enter the configuration directory:\n       cd %s\n", step, target)
		step++
	}
	if note := initConfigStepNote(opts); note != "" {
		fmt.Fprintf(output, "  %d. %s\n", step, note)
		step++
	}
	fmt.Fprintf(output, "  %d. Create an operator token to sign in:\n       jidoka token create \"$USER\"\n", step)
	step++
	fmt.Fprintf(output, "  %d. Start the control plane:\n       GH_TOKEN=$(gh auth token) jidoka start\n", step)
	step++
	fmt.Fprintf(output, "  %d. In another terminal, start the local runner:\n       GH_TOKEN=$(gh auth token) jidoka runner start\n", step)
}

func initConfigStepNote(opts initOptions) string {
	needHandle := opts.handle == ""
	needRepo := len(opts.repos) == 0
	needRunner := !opts.login

	var configPart string
	switch {
	case needHandle && needRepo:
		configPart = "Set github.handle and repositories in config.yaml"
	case needHandle:
		configPart = "Set github.handle in config.yaml"
	case needRepo:
		configPart = "Set github.repositories in config.yaml"
	}
	switch {
	case configPart != "" && needRunner:
		return configPart + ", and configure credentials (or set credentials: [] and login: true) in runner.yaml."
	case configPart != "":
		return configPart + "."
	case needRunner:
		return "Export ANTHROPIC_API_KEY for the runner, or set credentials: [] and login: true in runner.yaml to use this machine's CLI logins."
	default:
		return ""
	}
}

// ignoreStateDirectory adds the state directory to .gitignore, so the database
// and tokens are never committed with the configuration.
func ignoreStateDirectory(directory string, output io.Writer) error {
	path := filepath.Join(directory, gitignoreFile)
	body, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("read %s: %w", gitignoreFile, err)
	}
	for _, line := range strings.Split(string(body), "\n") {
		switch strings.TrimSpace(line) {
		case gitignoreEntry, strings.TrimPrefix(gitignoreEntry, "/"), strings.Trim(gitignoreEntry, "/"), "/" + config.StateDir:
			return nil
		}
	}
	if len(body) > 0 && !strings.HasSuffix(string(body), "\n") {
		body = append(body, '\n')
	}
	body = append(body, gitignoreEntry+"\n"...)
	if err := os.WriteFile(path, body, 0o644); err != nil {
		return fmt.Errorf("write %s: %w", gitignoreFile, err)
	}
	fmt.Fprintf(output, "added %s to %s\n", gitignoreEntry, gitignoreFile)
	return nil
}

// installFactory copies the shipped factory files, the starter factory and the
// skills, without replacing the team's files, and records their hashes in
// factory/manifest.yaml.
func installFactory(directory string, output io.Writer) error {
	factoryDir := filepath.Join(directory, starterFactory)
	if err := ensureDirectory(factoryDir); err != nil {
		return err
	}
	shipped := factory.Shipped()
	if err := fs.WalkDir(shipped, ".", func(rel string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if rel == "." {
				return nil
			}
			return ensureDirectory(filepath.Join(factoryDir, filepath.FromSlash(rel)))
		}
		parent := filepath.Dir(filepath.Join(factoryDir, filepath.FromSlash(rel)))
		if err := ensureDirectory(parent); err != nil {
			return err
		}
		body, err := fs.ReadFile(shipped, rel)
		if err != nil {
			return fmt.Errorf("read default %s/%s: %w", starterFactory, rel, err)
		}
		installRel := starterFactory + "/" + rel
		if err := installFile(directory, installRel, body, output); err != nil {
			return err
		}
		// Scripts are executable, so they can be run by hand too.
		if strings.HasPrefix(rel, "scripts/") {
			return os.Chmod(filepath.Join(directory, filepath.FromSlash(installRel)), 0o700)
		}
		return nil
	}); err != nil {
		return err
	}
	written, err := factory.InitManifest(factoryDir)
	if err != nil {
		return err
	}
	if written {
		fmt.Fprintf(output, "created %s/%s\n", starterFactory, factory.ManifestName)
	}
	return nil
}

// installRunnerToken makes the token the local runner starts with. A token named
// local whose file was lost can never be read again, so it is replaced.
func installRunnerToken(ctx context.Context, directory string, output io.Writer) error {
	path := filepath.Join(directory, runnerTokenFile)
	if _, err := os.Lstat(path); err == nil {
		fmt.Fprintf(output, "kept %s\n", runnerTokenFile)
		return nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("inspect existing %s: %w", runnerTokenFile, err)
	}
	jidokaConfig, err := config.LoadConfig(filepath.Join(directory, "config.yaml"))
	if err != nil {
		return err
	}
	db, err := database.Open(jidokaConfig.Server.Database)
	if err != nil {
		return err
	}
	defer db.Close()
	store := identityOn(db)
	token, err := store.CreateToken(ctx, localRunnerName, identity.RoleRunner)
	if errors.Is(err, identity.ErrTokenExists) {
		token, err = store.RegenerateToken(ctx, localRunnerName, identity.Maker{})
	}
	if err != nil {
		return fmt.Errorf("create runner token: %w", err)
	}
	return installFile(directory, runnerTokenFile, []byte(token+"\n"), output)
}

func installFile(root, name string, body []byte, output io.Writer) error {
	path := filepath.Join(root, filepath.FromSlash(name))
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		info, statErr := os.Lstat(path)
		if statErr != nil {
			return fmt.Errorf("inspect existing %s: %w", name, statErr)
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%s already exists and is not a regular file", name)
		}
		fmt.Fprintf(output, "kept %s\n", name)
		return nil
	}
	if err != nil {
		return fmt.Errorf("create %s: %w", name, err)
	}
	written, writeErr := file.Write(body)
	if writeErr == nil && written != len(body) {
		writeErr = io.ErrShortWrite
	}
	if closeErr := file.Close(); writeErr == nil {
		writeErr = closeErr
	}
	if writeErr != nil {
		_ = os.Remove(path)
		return fmt.Errorf("write %s: %w", name, writeErr)
	}
	fmt.Fprintf(output, "created %s\n", name)
	return nil
}

// ensureStateDirectory makes the state directory, or makes the one that is
// already there private, since it holds the database and tokens.
func ensureStateDirectory(path string, output io.Writer) error {
	if err := ensureDirectory(path); err != nil {
		return err
	}
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("inspect %s: %w", path, err)
	}
	if info.Mode().Perm()&0o077 == 0 {
		return nil
	}
	if err := os.Chmod(path, 0o700); err != nil {
		return fmt.Errorf("make %s private: %w", path, err)
	}
	fmt.Fprintf(output, "made %s/ private to you (it was %o)\n", config.StateDir, info.Mode().Perm())
	return nil
}

func ensureDirectory(path string) error {
	err := os.Mkdir(path, 0o700)
	if err == nil {
		return nil
	}
	if !errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("create directory %s: %w", path, err)
	}
	info, statErr := os.Lstat(path)
	if statErr != nil {
		return fmt.Errorf("inspect existing directory %s: %w", path, statErr)
	}
	if !info.IsDir() {
		return fmt.Errorf("%s already exists and is not a directory", path)
	}
	return nil
}
