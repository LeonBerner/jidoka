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
	"slices"
	"strconv"
	"strings"

	tsuneexamples "github.com/LeonBerner/tsune/examples"
	"github.com/LeonBerner/tsune/internal/config"
	"github.com/LeonBerner/tsune/internal/forge"
	"github.com/LeonBerner/tsune/internal/identity"
	"github.com/LeonBerner/tsune/internal/runnerconfig"
	"github.com/spf13/cobra"
	"go.yaml.in/yaml/v3"
)

const (
	gitignoreEntry  = "/" + config.StateDir + "/"
	runnerTokenFile = "runner.token"
	localRunnerName = "local"
)

var initialFiles = []string{configFile, runnerFile}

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
		Short: "Create the default Tsune configuration in ~/.tsune, or in a directory that you name",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			if options.configPath != "" {
				return initTakesFolder(filepath.Dir(options.configPath))
			}
			var directory string
			if len(args) == 1 {
				directory = args[0]
			}
			validated, err := validateInitOptions(initOpts, command.Flags().Changed("handle"))
			if err != nil {
				return err
			}
			return initializeTsune(command.Context(), directory, validated, options.stdout, options.stderr)
		},
	}
	command.Flags().StringSliceVar(&initOpts.repos, "repo", nil, "GitHub repository to allow, as owner/name (repeatable)")
	command.Flags().StringVar(&initOpts.handle, "handle", "", "GitHub login that commits and comments are made under (default the login of the token in GH_TOKEN)")
	command.Flags().StringVar(&initOpts.listen, "listen", "", "address the control plane listens on, as host:port (default 127.0.0.1:7331)")
	command.Flags().StringVar(&initOpts.publicURL, "public-url", "", "URL people and runners reach the control plane at, such as https://tsune.example.com")
	command.Flags().BoolVar(&initOpts.login, "login", false, "configure runner.yaml with credentials: [] and login: true to use this machine's CLI logins (with the sandbox, copied into each run's private home)")
	command.Flags().BoolVar(&initOpts.sandbox, "sandbox", false, "configure runner.yaml to run every step in the sandbox: Seatbelt on macOS, bubblewrap on Linux")
	return command
}

func initTakesFolder(folder string) error {
	return fmt.Errorf("init takes a directory in place of --config; run tsune init %s", shellWord(filepath.Clean(folder)))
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
		if !forge.ValidLogin(handle) {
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

func initializeTsune(ctx context.Context, rawDirectory string, initOpts initOptions, output, stderr io.Writer) error {
	directory, isDefault, err := makeInitDirectory(rawDirectory)
	if err != nil {
		return err
	}
	if err := ensureStateDirectory(filepath.Join(directory, config.StateDir), "", output); err != nil {
		return err
	}
	if err := ignoreStateDirectory(directory, output); err != nil {
		return err
	}

	for _, name := range initialFiles {
		body, err := tsuneexamples.Files.ReadFile(name)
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
	if err := installRunnerToken(ctx, directory, output, stderr); err != nil {
		return err
	}
	fmt.Fprintf(output, "Tsune configuration is ready in %s\n", directory)
	fmt.Fprintf(output, "You can keep config.yaml, runner.yaml and .gitignore in git. %s/ holds the database and tokens and stays out of git.\n", config.StateDir)
	if isDefault {
		directory = ""
	}
	printInitNextSteps(output, directory, initOpts)
	return nil
}

func makeInitDirectory(named string) (directory string, isDefault bool, err error) {
	folder, folderErr := defaultFolder()
	if named == "" {
		if folderErr != nil {
			return "", false, fmt.Errorf("%w, or name a directory with tsune init <directory>", folderErr)
		}
		_, err := makeDefaultFolder()
		return folder, true, err
	}
	if directory, err = filepath.Abs(named); err != nil {
		return "", false, fmt.Errorf("resolve %s: %w", named, err)
	}
	if folderErr == nil && directory == folder {
		_, err := makeDefaultFolder()
		return folder, true, err
	}
	if err := os.MkdirAll(directory, 0o755); err != nil {
		return "", false, fmt.Errorf("create directory %s: %w", directory, err)
	}
	return directory, false, nil
}

func customizeInitialFile(name string, body []byte, opts initOptions) ([]byte, error) {
	switch name {
	case configFile:
		return customizeInitConfig(body, opts)
	case runnerFile:
		return customizeInitRunner(body, opts)
	default:
		return body, nil
	}
}

func customizeInitConfig(body []byte, opts initOptions) ([]byte, error) {
	for _, setting := range []struct{ placeholder, key, value string }{
		{"\n  listen: 127.0.0.1:7331\n", "listen", opts.listen},
		{"\n  # public_url: https://tsune.example.com\n", "public_url", opts.publicURL},
		{"\n  # handle: tsune-bot\n", "handle", opts.handle},
	} {
		if setting.value == "" {
			continue
		}
		if !bytes.Contains(body, []byte(setting.placeholder)) {
			return nil, fmt.Errorf("customize config.yaml: default %s placeholder not found", setting.key)
		}
		// Marshal quotes a value YAML would read otherwise, such as [::]:7331.
		value, err := yaml.Marshal(setting.value)
		if err != nil {
			return nil, err
		}
		body = bytes.Replace(body, []byte(setting.placeholder), []byte("\n  "+setting.key+": "+strings.TrimSpace(string(value))+"\n"), 1)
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

func printInitNextSteps(output io.Writer, directory string, opts initOptions) {
	fmt.Fprintln(output, "\nNext steps:")
	step := 1
	var server, runner string
	if directory != "" {
		server, runner = configFlag(filepath.Join(directory, configFile)), configFlag(filepath.Join(directory, runnerFile))
	}
	if note := initConfigStepNote(opts); note != "" {
		fmt.Fprintf(output, "  %d. %s\n", step, note)
		step++
	}
	fmt.Fprintf(output, "  %d. Create an operator token to sign in:\n       tsune token create \"$USER\"%s\n", step, server)
	step++
	fmt.Fprintf(output, "  %d. Start the control plane:\n       GH_TOKEN=$(gh auth token) tsune start%s\n", step, server)
	step++
	fmt.Fprintf(output, "  %d. In another terminal, start the local runner:\n       GH_TOKEN=$(gh auth token) tsune runner start%s\n", step, runner)
	step++
	repository := "owner/name"
	if len(opts.repos) > 0 {
		repository = opts.repos[0]
	}
	fmt.Fprintf(output, "  %d. Start your first job:\n       tsune job start --repo %s%s %s\n", step, shellWord(repository), server, promptToWrite)
}

func initConfigStepNote(opts initOptions) string {
	needRepo := len(opts.repos) == 0
	needRunner := !opts.login

	var configPart string
	if needRepo {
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

// installRunnerToken makes the token the local runner starts with. A token named
// local whose file was lost can never be read again, so it is replaced.
func installRunnerToken(ctx context.Context, directory string, output, stderr io.Writer) error {
	runnerConfig, err := runnerconfig.Load(filepath.Join(directory, runnerFile))
	if err != nil {
		return err
	}
	name, err := filepath.Rel(directory, runnerConfig.TokenFile)
	if err != nil {
		return fmt.Errorf("find the token file: %w", err)
	}
	if filepath.IsLocal(name) && !strings.HasPrefix(name, config.StateDir+string(filepath.Separator)) {
		fmt.Fprintf(stderr, "tsune: warning: %s holds a token outside %s/, so git shows it unless a .gitignore hides it\n", name, config.StateDir)
	}
	unlock, err := lockDirectory(ctx, filepath.Join(directory, config.StateDir))
	if errors.Is(err, errLocked) {
		return fmt.Errorf("%w; stop it, then run tsune init again", err)
	}
	if err != nil {
		fmt.Fprintf(stderr, "tsune: warning: run only one tsune init at a time here, because it cannot take its lock: %v\n", err)
	} else {
		defer unlock()
	}
	if info, err := os.Lstat(runnerConfig.TokenFile); err == nil {
		if info.Mode().IsRegular() && info.Size() == 0 {
			return fmt.Errorf("%s is empty; delete it, then run tsune init again", runnerConfig.TokenFile)
		}
		fmt.Fprintf(output, "kept %s\n", name)
		return nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("inspect existing %s: %w", name, err)
	}
	if err := os.MkdirAll(filepath.Dir(runnerConfig.TokenFile), 0o700); err != nil {
		return fmt.Errorf("make the folder of the token file: %w", err)
	}
	tsuneConfig, err := config.LoadConfig(filepath.Join(directory, configFile))
	if err != nil {
		return err
	}
	db, err := openDatabaseOf(tsuneConfig, stderr)
	if err != nil {
		return err
	}
	defer db.Close()
	store := identityOn(db)
	err = writePrivateFile(runnerConfig.TokenFile, temporaryFor(runnerConfig.TokenFile), func() (string, error) {
		token, err := store.CreateToken(ctx, localRunnerName, identity.RoleRunner)
		if !errors.Is(err, identity.ErrTokenExists) && !errors.Is(err, identity.ErrTokenNameUsed) {
			return token, err
		}
		tokens, err := store.ListTokens(ctx)
		if err != nil {
			return "", err
		}
		local, found := activeToken(tokens, localRunnerName)
		if !found {
			return "", refuseLocalToken(tsuneConfig.Path(), runnerConfig.TokenFile, tokens, "is revoked")
		}
		if local.Role != identity.RoleRunner {
			return "", refuseLocalToken(tsuneConfig.Path(), runnerConfig.TokenFile, tokens, "is not a runner token")
		}
		return store.RegenerateToken(ctx, localRunnerName, identity.Maker{})
	})
	if err != nil {
		return err
	}
	fmt.Fprintf(output, "created %s\n", name)
	return nil
}

func refuseLocalToken(configPath, tokenFile string, tokens []identity.TokenInfo, problem string) error {
	name := localRunnerName
	for next := 2; slices.ContainsFunc(tokens, func(token identity.TokenInfo) bool { return token.Name == name }); next++ {
		name = fmt.Sprintf("%s-%d", localRunnerName, next)
	}
	return fmt.Errorf("the token %q %s, so tsune init cannot replace it. To make a new token, run this command:\n  (umask 077; tsune token create %s --runner%s > %s)",
		localRunnerName, problem, name, configFlagFor(configPath), shellWord(tokenFile))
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
