package ship

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"go.yaml.in/yaml/v3"
)

const (
	// RepositoryChecksPath is where a repository declares its checks.
	RepositoryChecksPath = ".jidoka/checks.yaml"
	// ChecksFile is what RunChecks found, in the control directory.
	ChecksFile = "checks.json"

	maxRepositoryChecks = 20
	// maxCheckOutput is how much of the end of one check's output checks.json
	// keeps, before the whole file has to fit its limit.
	maxCheckOutput = 16 << 10
)

var checkNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,39}$`)

// RepositoryCheck is a command the repository declares, such as its linter or
// its unit tests. Unlike a FormalCheck it runs on every change.
type RepositoryCheck struct {
	Name string
	// Command runs with sh from the repository's root, and passes when it
	// exits 0.
	Command string
	// Timeout is 0 when only the step's own timeout counts.
	Timeout time.Duration
}

// ParseRepositoryChecks refuses a key it does not know and a file with no
// checks, so a misspelled file never passes as one that asks for nothing.
func ParseRepositoryChecks(body string) ([]RepositoryCheck, error) {
	var file struct {
		Checks []struct {
			Name    string `yaml:"name"`
			Command string `yaml:"command"`
			Timeout string `yaml:"timeout"`
		} `yaml:"checks"`
	}
	decoder := yaml.NewDecoder(strings.NewReader(body))
	decoder.KnownFields(true)
	if err := decoder.Decode(&file); err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return nil, errors.New("must hold one YAML document")
	}
	switch count := len(file.Checks); {
	case count == 0:
		return nil, errors.New("lists no checks: add one under checks, or delete the file")
	case count > maxRepositoryChecks:
		return nil, fmt.Errorf("lists %d checks, more than %d", count, maxRepositoryChecks)
	}
	seen := map[string]bool{}
	checks := make([]RepositoryCheck, 0, len(file.Checks))
	for _, entry := range file.Checks {
		check := RepositoryCheck{Name: entry.Name, Command: strings.TrimSpace(entry.Command)}
		switch {
		case !checkNamePattern.MatchString(check.Name):
			return nil, fmt.Errorf("names a check %q: use at most 40 lowercase letters, digits, - and _", check.Name)
		case seen[check.Name]:
			return nil, fmt.Errorf("names two checks %s", check.Name)
		case check.Command == "":
			return nil, fmt.Errorf("gives check %s no command", check.Name)
		}
		if entry.Timeout != "" {
			timeout, err := time.ParseDuration(entry.Timeout)
			if err != nil || timeout <= 0 {
				return nil, fmt.Errorf("gives check %s the timeout %q: use a positive duration such as 10m", check.Name, entry.Timeout)
			}
			check.Timeout = timeout
		}
		seen[check.Name] = true
		checks = append(checks, check)
	}
	return checks, nil
}

type RepositoryCheckReport struct {
	Name    string `json:"name"`
	Command string `json:"command"`
	// Result is CheckPass or CheckFail.
	Result Result `json:"result"`
	// ExitCode is -1 when the command did not run to an end of its own.
	ExitCode int `json:"exit_code"`
	// Output is the end of what the command printed, with secrets masked.
	Output string `json:"output"`
	// OutputCut says that Output lacks the start of what the command printed.
	OutputCut bool `json:"output_cut,omitempty"`
}

type RepositoryChecks struct {
	Head   string                  `json:"head"`
	Checks []RepositoryCheckReport `json:"checks"`
}

func (c RepositoryChecks) Failed() []string {
	var names []string
	for _, check := range c.Checks {
		if check.Result == CheckFail {
			names = append(names, check.Name)
		}
	}
	return names
}

// CheckCommand runs a check's command from the repository's root, with both of
// its streams going to output. The error is why the command did not run to an
// end of its own.
type CheckCommand func(ctx context.Context, command string, output io.Writer) (exitCode int, err error)

type ChecksOptions struct {
	Git Git
	Run CheckCommand
	// Base is the base branch's ref. The checks come from it, never from the
	// change, so a change cannot turn off the checks that run on it.
	Base string
	// Control is the control directory.
	Control string
	// Secrets are the values checks.json never shows. The runner masks the
	// step's log, but not a control file.
	Secrets []string
	Log     io.Writer
}

// RunChecks runs every check the base branch declares, in order, even after one
// fails, and writes checks.json. It returns an error only when it cannot read
// the checks or write the file. It removes any checks.json first, so the file
// is there only when the checks ran.
func RunChecks(ctx context.Context, options ChecksOptions) (RepositoryChecks, error) {
	if options.Log == nil {
		options.Log = io.Discard
	}
	path := filepath.Join(options.Control, ChecksFile)
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return RepositoryChecks{}, err
	}
	head, err := commitOf(ctx, options.Git, "HEAD")
	if err != nil {
		return RepositoryChecks{}, err
	}
	declared, err := repositoryChecksAt(ctx, options.Git, options.Base)
	if err != nil {
		return RepositoryChecks{}, err
	}
	checks := RepositoryChecks{Head: head, Checks: []RepositoryCheckReport{}}
	for _, check := range declared {
		report := runCheck(ctx, options, check)
		if ctx.Err() != nil {
			return RepositoryChecks{}, ctx.Err()
		}
		fmt.Fprintf(options.Log, "%s: %s\n", report.Name, report.Result)
		checks.Checks = append(checks.Checks, report)
	}
	body, err := checks.encode()
	if err != nil {
		return RepositoryChecks{}, err
	}
	return checks, os.WriteFile(path, body, 0o600)
}

// repositoryChecksAt is empty when the commit has no RepositoryChecksPath.
func repositoryChecksAt(ctx context.Context, git Git, ref string) ([]RepositoryCheck, error) {
	base, err := commitOf(ctx, git, ref)
	if err != nil {
		return nil, err
	}
	listed, err := gitOutput(ctx, git, "ls-tree", "--full-tree", "--name-only", base, "--", RepositoryChecksPath)
	if err != nil {
		return nil, fmt.Errorf("look for %s on %s: %w", RepositoryChecksPath, ref, err)
	}
	if listed == "" {
		return nil, nil
	}
	body, err := gitOutput(ctx, git, "cat-file", "blob", base+":"+RepositoryChecksPath)
	if err != nil {
		return nil, fmt.Errorf("read %s on %s: %w", RepositoryChecksPath, ref, err)
	}
	checks, err := ParseRepositoryChecks(body)
	if err != nil {
		return nil, fmt.Errorf("%s on %s %w", RepositoryChecksPath, ref, err)
	}
	return checks, nil
}

func runCheck(ctx context.Context, options ChecksOptions, check RepositoryCheck) RepositoryCheckReport {
	fmt.Fprintf(options.Log, "▸ %s: %s\n", check.Name, check.Command)
	if check.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, check.Timeout)
		defer cancel()
	}
	tail := &maskedTail{masker: runnerv1.NewMasker(options.Secrets...)}
	output := io.MultiWriter(options.Log, tail)
	code, err := options.Run(ctx, check.Command, output)
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		code = -1
		fmt.Fprintf(output, "\njidoka check: stopped %s after its timeout of %s\n", check.Name, check.Timeout)
	case err != nil:
		code = -1
		fmt.Fprintf(output, "\njidoka check: %v\n", err)
	}
	report := RepositoryCheckReport{Name: check.Name, Command: check.Command, Result: CheckPass, ExitCode: code}
	if code != 0 {
		report.Result = CheckFail
	}
	report.Output, report.OutputCut = tail.end()
	return report
}

// encode fits checks.json in a control file. It cuts what passing checks
// printed before it cuts what explains a failure.
func (c RepositoryChecks) encode() ([]byte, error) {
	for _, result := range []Result{CheckPass, CheckFail} {
		for limit := maxCheckOutput; ; limit /= 2 {
			for i := range c.Checks {
				if check := &c.Checks[i]; check.Result == result && len(check.Output) > limit {
					check.Output, check.OutputCut = endOf(check.Output, limit), true
				}
			}
			var body bytes.Buffer
			encoder := json.NewEncoder(&body)
			encoder.SetEscapeHTML(false)
			encoder.SetIndent("", "  ")
			if err := encoder.Encode(c); err != nil {
				return nil, err
			}
			if body.Len() <= runnerv1.MaxControlFileBytes {
				return body.Bytes(), nil
			}
			if limit == 0 {
				break
			}
		}
	}
	return nil, fmt.Errorf("%s does not fit in %d KiB even without output: shorten the commands in %s", ChecksFile, runnerv1.MaxControlFileBytes>>10, RepositoryChecksPath)
}

// endOf cuts between characters, never inside one.
func endOf(text string, limit int) string {
	return strings.ToValidUTF8(text[max(0, len(text)-limit):], "")
}

// maskedTail keeps the end of what is written to it. It masks before it cuts,
// so no secret is cut into an unknown one.
type maskedTail struct {
	masker *runnerv1.Masker
	kept   []byte
	cut    bool
}

func (t *maskedTail) Write(p []byte) (int, error) {
	t.keep(t.masker.Write(p))
	return len(p), nil
}

func (t *maskedTail) keep(masked []byte) {
	t.kept = append(t.kept, masked...)
	if extra := len(t.kept) - maxCheckOutput; extra > 0 {
		t.kept, t.cut = append(t.kept[:0], t.kept[extra:]...), true
	}
}

func (t *maskedTail) end() (string, bool) {
	t.keep(t.masker.Flush())
	return endOf(string(t.kept), maxCheckOutput), t.cut
}
