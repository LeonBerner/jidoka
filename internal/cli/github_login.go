package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/mattn/go-isatty"
	"golang.org/x/sys/unix"

	"github.com/LeonBerner/tsune/internal/config"
	githubforge "github.com/LeonBerner/tsune/internal/forge/github"
)

const (
	loginAnswerFile = "gh-login"
	loginYes        = "yes"
	loginNo         = "no"
	maxLoginAnswer  = 1 << 10
)

func checkLoginAnswer(answer string) error {
	switch answer {
	case "", loginYes, loginNo:
		return nil
	}
	return wrongUse(fmt.Errorf("--gh-login is %q; use --gh-login=yes to let Tsune use the login of the GitHub CLI, or --gh-login=no", answer))
}

type loginOfGitHubCLI struct {
	options       *commandOptions
	configPath    string
	log           io.Writer
	prepareFolder func() error
}

// withGitHubLogin gives a server that has no token the login of the GitHub CLI, after a yes of the
// person. Nothing calls gh before that yes.
func (l loginOfGitHubCLI) withGitHubLogin(ctx context.Context, tsuneConfig config.Config, answer string) (config.Config, error) {
	if answer != "" {
		if err := l.keep(answer); err != nil {
			return config.Config{}, err
		}
	}
	if token, _ := tsuneConfig.GitHub.Token(os.Getenv); token != "" || tsuneConfig.GitHub.App != nil {
		return tsuneConfig, nil
	}
	if answer == "" {
		var err error
		if answer, err = l.kept(); err != nil {
			return config.Config{}, err
		}
	}
	terminal, _ := l.options.stdin.(*os.File)
	if answer == "" && hasGitHubCLI() && isTerminal(terminal) && isTerminal(l.options.stderr) && !inBackground(terminal) {
		var err error
		if answer, err = askForLogin(ctx, terminal, l.options.stderr); err != nil {
			return config.Config{}, err
		}
		if answer != "" {
			if err := l.keep(answer); err != nil {
				return config.Config{}, err
			}
		}
	}
	if answer != loginYes {
		return tsuneConfig, nil
	}
	if !hasGitHubCLI() {
		return config.Config{}, errors.New("you let Tsune use the login of the GitHub CLI, and gh is not on PATH; install it, or export GH_TOKEN")
	}
	token, err := githubforge.StoredToken(ctx)
	if err != nil {
		return config.Config{}, fmt.Errorf("you let Tsune use the login of the GitHub CLI, and gh gives none: %w. Run gh auth login, then tsune start%s again, or export GH_TOKEN", err, configFlag(l.options.configPath))
	}
	return tsuneConfig.WithGitHubCLI(token), nil
}

// loginAdvice is empty on a machine without gh.
func loginAdvice(options *commandOptions) string {
	if !hasGitHubCLI() {
		return ""
	}
	return fmt.Sprintf("to use the login of the GitHub CLI, run tsune start --gh-login=yes%s", configFlag(options.configPath))
}

func hasGitHubCLI() bool {
	_, err := exec.LookPath("gh")
	return err == nil
}

func isTerminal(stream any) bool {
	file, ok := stream.(*os.File)
	return ok && file != nil && isatty.IsTerminal(file.Fd())
}

// inBackground is true for a start with "&", which the shell stops when it uses the input of the terminal.
func inBackground(terminal *os.File) bool {
	group, err := unix.IoctlGetInt(int(terminal.Fd()), unix.TIOCGPGRP)
	return err == nil && group != unix.Getpgrp()
}

// askForLogin gives no answer when the person ends the input before the end of a line.
func askForLogin(ctx context.Context, terminal *os.File, output io.Writer) (string, error) {
	// What came before the question, such as a pasted line, is no answer to it.
	if err := discardInput(terminal); err != nil {
		return "", fmt.Errorf("empty the input of the terminal before a question: %w", err)
	}
	fmt.Fprint(output, "Tsune needs a GitHub token, and GH_TOKEN is not set.\n"+
		"With your login of the GitHub CLI, the control plane can read, comment, change issues and pull requests, and merge on GitHub as you. The login can often do more.\n"+
		"Agents do not get it. A runner needs its own GH_TOKEN.\n"+
		"Use your login of the GitHub CLI for this folder? [y/N] ")
	type reply struct {
		line string
		err  error
	}
	replied := make(chan reply, 1)
	go func() {
		line, err := bufio.NewReader(terminal).ReadString('\n')
		replied <- reply{line, err}
	}()
	select {
	case <-ctx.Done():
		fmt.Fprintln(output)
		return "", errors.New("stopped, and no answer was kept")
	case got := <-replied:
		if got.err != nil {
			fmt.Fprintln(output)
			if errors.Is(got.err, io.EOF) {
				return "", nil
			}
			return "", fmt.Errorf("read the answer: %w", got.err)
		}
		switch strings.ToLower(strings.TrimSpace(got.line)) {
		case "y", loginYes:
			return loginYes, nil
		}
		return loginNo, nil
	}
}

func (l loginOfGitHubCLI) keep(answer string) error {
	if err := l.prepareFolder(); err != nil {
		return err
	}
	path, err := statePath(l.configPath, loginAnswerFile)
	if err != nil {
		return err
	}
	if err := prepareStateFor(l.configPath, 0o700, path); err != nil {
		return err
	}
	if err := ensureStateDirectory(filepath.Dir(path), "tsune: ", l.log); err != nil {
		return err
	}
	if info, err := os.Lstat(path); err == nil && info.IsDir() {
		return l.noFile(path)
	}
	return writePrivateFile(path, temporaryFor(path), func() (string, error) { return answer, nil })
}

func (l loginOfGitHubCLI) noFile(path string) error {
	return fmt.Errorf("%s is no file, so Tsune cannot keep or read your answer about the login of the GitHub CLI; delete it, then run tsune start --gh-login=yes%s, or give no as the answer", path, configFlag(l.options.configPath))
}

// kept gives no answer for a file with another word, and for one that another user can write.
func (l loginOfGitHubCLI) kept() (string, error) {
	path, err := statePath(l.configPath, loginAnswerFile)
	if err != nil {
		return "", err
	}
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if errors.Is(err, syscall.ELOOP) {
		return "", l.noFile(path)
	}
	if err != nil {
		return "", fmt.Errorf("read the answer about the login of the GitHub CLI: %w; to answer again, run tsune start --gh-login=yes%s, or give no as the answer", err, configFlag(l.options.configPath))
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", l.noFile(path)
	}
	folder, err := os.Stat(filepath.Dir(path))
	if err != nil {
		return "", err
	}
	open := ""
	switch {
	case othersCanWrite(info):
		open = path
	case othersCanWrite(folder):
		open = filepath.Dir(path)
	}
	if open != "" {
		fmt.Fprintf(l.log, "tsune: warning: %s belongs to another user, or other users can write to it, so your answer about the login of the GitHub CLI does not count\n", open)
		return "", nil
	}
	body, err := io.ReadAll(io.LimitReader(file, maxLoginAnswer))
	if err != nil {
		return "", fmt.Errorf("read the answer about the login of the GitHub CLI: %w", err)
	}
	answer := strings.TrimSpace(string(body))
	if answer != loginYes && answer != loginNo {
		return "", nil
	}
	return answer, nil
}

func othersCanWrite(info os.FileInfo) bool {
	owner, known := info.Sys().(*syscall.Stat_t)
	return !known || int(owner.Uid) != os.Geteuid() || info.Mode().Perm()&0o022 != 0
}
