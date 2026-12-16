package ship

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"unicode"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// DefaultPushGuard is what jidoka push checks a change against where the
// pipeline's push_guard: block says nothing. The byte limit stays below what a
// checkpoint keeps (runnerv1.MaxPatchBytes), so a change held for its size can
// still be pushed by the person who allows it.
//
// The tripwire's list is its own: it decides who merges, and this one decides
// what may leave the workspace.
func DefaultPushGuard() runnerv1.PushGuard {
	return runnerv1.PushGuard{
		Protect: []string{
			// Every top-level dot-directory: CI workflows, agent settings, git hooks
			// and Jidoka's own .jidoka/.
			".*/**",
			".mcp.json", ".npmrc", ".yarnrc.yml", ".gitlab-ci.yml",
			"**/AGENTS.md", "**/CLAUDE.md",
			"**/package.json", "**/package-lock.json", "**/yarn.lock", "**/pnpm-lock.yaml",
			"**/go.mod", "**/go.sum",
			"**/Cargo.toml", "**/Cargo.lock",
			"**/pyproject.toml", "**/poetry.lock", "**/uv.lock", "**/requirements*.txt",
			"**/Gemfile", "**/Gemfile.lock",
			"**/composer.json", "**/composer.lock",
		},
		MaxFiles: 100,
		MaxBytes: 1 << 20,
	}
}

// Secret is a variable of the step whose value no push may carry.
type Secret struct{ Name, Value string }

// Scan runs a push guard's scanner, a shell command, with patch as its stdin.
// It returns an error unless the command exited with 0.
type Scan func(ctx context.Context, command string, patch io.Reader) error

// Guard checks a change before it is pushed.
type Guard struct {
	Git Git
	// Base is the base branch the change is read against.
	Base    string
	Policy  runnerv1.PushGuard
	Secrets []Secret
	Scan    Scan
}

// Findings says what in the change base...HEAD, and in the commits a push
// would send, holds the push: none when it may go. Each finding names a path, a
// line or a commit, never a secret's value. Secrets come first, so a list cut
// short still shows them. An error means the change could not be checked.
func (g Guard) Findings(ctx context.Context) ([]string, error) {
	if g.Base == "" {
		g.Base = runnerv1.DefaultBaseRef
	}
	var findings []string
	for _, check := range []func(context.Context) ([]string, error){g.secrets, g.protectedPaths, g.limits, g.scanner} {
		found, err := check(ctx)
		if err != nil {
			return nil, err
		}
		findings = append(findings, found...)
	}
	return findings, nil
}

// diff runs git diff on the change. The options keep the repository's
// attributes and git's configuration, which a step can write, from running a
// program or hiding a line.
func (g Guard) diff(ctx context.Context, stdout io.Writer, args ...string) error {
	args = append([]string{"diff", "--no-ext-diff", "--no-textconv", "--no-color"}, args...)
	return g.run(ctx, stdout, args...)
}

func (g Guard) run(ctx context.Context, stdout io.Writer, args ...string) error {
	if stderr, err := g.Git(ctx, stdout, args...); err != nil {
		return errors.New(firstLine(stderr, err))
	}
	return nil
}

func (g Guard) change() string { return g.Base + "...HEAD" }

// protectedPaths has git match the policy's patterns, as pathspecs from the
// repository's root. Renames are off, so a file moved out of a protected
// folder still shows there as removed.
func (g Guard) protectedPaths(ctx context.Context) ([]string, error) {
	if len(g.Policy.Protect) == 0 {
		return nil, nil
	}
	args := []string{"--no-renames", "--name-only", "-z", g.change(), "--"}
	for _, pattern := range g.Policy.Protect {
		args = append(args, ":(top,glob,icase)"+pattern)
	}
	for _, pattern := range g.Policy.Allow {
		args = append(args, ":(top,exclude,glob,icase)"+pattern)
	}
	paths, err := g.paths(ctx, args...)
	if err != nil {
		return nil, fmt.Errorf("look for protected paths: %w", err)
	}
	var findings []string
	for _, path := range paths {
		findings = append(findings, "changes protected path "+shownPath(path))
	}
	return findings, nil
}

func (g Guard) paths(ctx context.Context, args ...string) ([]string, error) {
	var names bytes.Buffer
	if err := g.diff(ctx, &names, args...); err != nil {
		return nil, err
	}
	return slices.DeleteFunc(strings.Split(names.String(), "\x00"), func(path string) bool { return path == "" }), nil
}

func (g Guard) limits(ctx context.Context) ([]string, error) {
	files, err := g.paths(ctx, "--find-renames", "--name-only", "-z", g.change())
	if err != nil {
		return nil, fmt.Errorf("count the changed files: %w", err)
	}
	var size byteCount
	if err := g.diff(ctx, &size, "--binary", g.change()); err != nil {
		return nil, fmt.Errorf("measure the change: %w", err)
	}
	var findings []string
	if len(files) > g.Policy.MaxFiles {
		findings = append(findings, fmt.Sprintf("changes %d files, over the limit of %d", len(files), g.Policy.MaxFiles))
	}
	if int64(size) > g.Policy.MaxBytes {
		findings = append(findings, fmt.Sprintf("changes %d bytes, over the limit of %d", size, g.Policy.MaxBytes))
	}
	return findings, nil
}

type byteCount int64

func (c *byteCount) Write(p []byte) (int, error) {
	*c += byteCount(len(p))
	return len(p), nil
}

// patchOptions show every added line as text, whatever the repository's
// attributes call binary, under the a/ and b/ prefixes diff readers expect.
var patchOptions = []string{"--find-renames", "--unified=0", "--text", "--src-prefix=a/", "--dst-prefix=b/"}

// secrets looks at the lines the change adds, and then at each commit the push
// would send: its message, and the lines it adds even when a later commit takes
// them out again, since the forge keeps those too.
func (g Guard) secrets(ctx context.Context) ([]string, error) {
	var patch bytes.Buffer
	if err := g.diff(ctx, &patch, append(slices.Clone(patchOptions), g.change())...); err != nil {
		return nil, fmt.Errorf("look for secrets in the change: %w", err)
	}
	var findings []string
	// seen is each secret the change itself shows, by what it is and its file.
	seen := map[string]bool{}
	for _, hunk := range addedHunks(patch.String()) {
		for _, secret := range g.find(hunk.text) {
			seen[secret.what+"\x00"+hunk.path] = true
			findings = addFinding(findings, fmt.Sprintf("adds what looks like %s at %s", secret.what, hunk.at(secret.offset)))
		}
	}

	pushed := []string{"HEAD", "--not", g.Base, "--remotes=origin"}
	var messages bytes.Buffer
	if err := g.run(ctx, &messages, append([]string{"log", "--no-show-signature", "--no-color", "-z", "--format=%H%n%B"}, pushed...)...); err != nil {
		return nil, fmt.Errorf("look for secrets in the commit messages: %w", err)
	}
	for entry := range strings.SplitSeq(messages.String(), "\x00") {
		commit, message, _ := strings.Cut(entry, "\n")
		for _, secret := range g.find(message) {
			findings = addFinding(findings, fmt.Sprintf("has what looks like %s in the message of commit %s", secret.what, shortSHA(commit)))
		}
	}

	var commits bytes.Buffer
	args := append([]string{"log", "--no-show-signature", "--no-color", "--no-ext-diff", "--no-textconv", "--no-merges", "--format=" + commitLine + "%H", "--patch"}, patchOptions...)
	if err := g.run(ctx, &commits, append(args, pushed...)...); err != nil {
		return nil, fmt.Errorf("look for secrets in the commits: %w", err)
	}
	for _, hunk := range addedHunks(commits.String()) {
		for _, secret := range g.find(hunk.text) {
			if !seen[secret.what+"\x00"+hunk.path] {
				findings = addFinding(findings, fmt.Sprintf("adds what looks like %s at %s in commit %s", secret.what, hunk.at(secret.offset), shortSHA(hunk.commit)))
			}
		}
	}
	return findings, nil
}

type foundSecret struct {
	what   string
	offset int
}

func (g Guard) find(text string) []foundSecret {
	values := make([]string, len(g.Secrets))
	for index, secret := range g.Secrets {
		values[index] = secret.Value
	}
	var found []foundSecret
	for _, finding := range runnerv1.FindSecrets(text, values...) {
		what := finding.Name
		if what == "" {
			what = "the value of " + g.Secrets[finding.Value].Name
		}
		found = append(found, foundSecret{what, finding.Offset})
	}
	return found
}

// scanner runs the team's own scanner on the change's patch. One that cannot
// run holds the push too, so a scanner missing on a runner is never a pass.
func (g Guard) scanner(ctx context.Context) ([]string, error) {
	if g.Policy.Scanner == "" {
		return nil, nil
	}
	var patch bytes.Buffer
	if err := g.diff(ctx, &patch, "--binary", g.change()); err != nil {
		return nil, fmt.Errorf("read the change for the scanner: %w", err)
	}
	if err := g.Scan(ctx, g.Policy.Scanner, &patch); err != nil {
		return []string{fmt.Sprintf("does not pass the scanner (%v), whose output is in the step log", err)}, nil
	}
	return nil, nil
}

// commitLine starts the line git log prints before each commit's patch.
const commitLine = "commit "

// addedHunk is the lines one hunk of a patch without context adds, which
// follow each other in the new file.
type addedHunk struct {
	commit, path string
	line         int
	text         string
}

func (h addedHunk) at(offset int) string {
	return fmt.Sprintf("%s:%d", shownPath(h.path), h.line+strings.Count(h.text[:offset], "\n"))
}

// addedHunks reads what a patch made with patchOptions adds, whole hunks at a
// time, so a secret of several lines is found whole.
func addedHunks(patch string) []addedHunk {
	var hunks []addedHunk
	var current addedHunk
	var text strings.Builder
	end := func() {
		if text.Len() > 0 {
			current.text = text.String()
			hunks = append(hunks, current)
			text.Reset()
		}
	}
	for kind, raw := range diffLines(patch) {
		line := strings.TrimRight(raw, "\r\n")
		switch {
		case kind == addedLine:
			text.WriteString(line[1:] + "\n")
		case kind != headerLine:
		case strings.HasPrefix(line, commitLine):
			end()
			current.commit = strings.TrimPrefix(line, commitLine)
		case strings.HasPrefix(line, "+++ "):
			end()
			current.path = strings.TrimPrefix(diffPath(line[4:]), "b/")
		case strings.HasPrefix(line, "@@ "):
			end()
			current.line = hunkStart(line)
		}
	}
	end()
	return hunks
}

// hunkStart reads the line of the new file a "@@ -a,b +c,d @@" hunk starts at.
func hunkStart(header string) int {
	if fields := strings.Fields(header); len(fields) > 2 {
		first, _, _ := strings.Cut(strings.TrimPrefix(fields[2], "+"), ",")
		if line, err := strconv.Atoi(first); err == nil {
			return line
		}
	}
	return 0
}

// maxShownPath keeps a finding below runnerv1.MaxPushFindingBytes.
const maxShownPath = 250

// shownPath is path on one line, without what a terminal would act on. A long
// path keeps its end, which names the file.
func shownPath(path string) string {
	if strings.ContainsFunc(path, func(r rune) bool { return !unicode.IsPrint(r) || r == unicode.ReplacementChar }) {
		path = strconv.Quote(path)
	}
	if len(path) > maxShownPath {
		path = "…" + strings.ToValidUTF8(path[len(path)-maxShownPath:], "")
	}
	return path
}

// PushHeldError means the push guard found something in the change, so nothing
// was pushed and a person decides.
type PushHeldError struct{ Findings []string }

func (err *PushHeldError) Error() string { return "Push held: " + strings.Join(err.Findings, "; ") }

// heldFindings is findings within what a runnerv1.PushHeld takes.
func heldFindings(findings []string) []string {
	kept := slices.Clone(findings)
	if len(kept) > runnerv1.MaxPushFindings {
		kept = append(kept[:runnerv1.MaxPushFindings-1], fmt.Sprintf("and %d more findings, in the step log", len(findings)-runnerv1.MaxPushFindings+1))
	}
	for index, finding := range kept {
		if len(finding) > runnerv1.MaxPushFindingBytes {
			kept[index] = strings.ToValidUTF8(finding[:runnerv1.MaxPushFindingBytes-len("…")], "") + "…"
		}
	}
	return kept
}

func writePushHeld(path string, findings []string) error {
	body, err := json.Marshal(runnerv1.PushHeld{Findings: findings})
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(body, '\n'), 0o600)
}

// ParsePushHeld strictly checks the body of a push-held.json, which any step
// can write.
func ParsePushHeld(body []byte) (runnerv1.PushHeld, error) {
	var held runnerv1.PushHeld
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&held); err != nil {
		return runnerv1.PushHeld{}, fmt.Errorf("%s is not valid JSON: %w", runnerv1.PushHeldFile, err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return runnerv1.PushHeld{}, fmt.Errorf("%s must hold one JSON object", runnerv1.PushHeldFile)
	}
	if err := held.Validate(); err != nil {
		return runnerv1.PushHeld{}, fmt.Errorf("%s: %w", runnerv1.PushHeldFile, err)
	}
	return held, nil
}
