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
	"slices"
	"strconv"
	"strings"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// HoldoutFile is the file jidoka holdout writes in the control directory.
const HoldoutFile = "holdout.json"

// HoldoutCommand runs the held-out tests from the repository's root, with
// files, the held-out files in place, named one to a line in
// JIDOKA_HOLDOUT_FILES. It returns the command's exit code and the end of what
// it printed, or -1 and why when the command did not run to an end of its own.
type HoldoutCommand func(ctx context.Context, files []string) (exitCode int, output string)

// HoldoutOptions configures jidoka holdout.
type HoldoutOptions struct {
	// Git runs git at the root of the workspace's repository, with the step's
	// own forge token, which the fetch of the pull request needs.
	Git Git
	// Run runs Command.
	Run HoldoutCommand
	// Command is what Run runs, as holdout.json records it.
	Command []string
	// Base is the commit the replayed job started from: the eval job's
	// JIDOKA_BASE_SHA.
	Base string
	// PullRequest is the replayed job's merged pull request, JIDOKA_REPLAY_PR,
	// or 0 when it has none.
	PullRequest int
	// Control is the control directory, where holdout.json goes.
	Control string
	Log     io.Writer
}

// Holdout runs the tests the job an eval job replays added, on the eval job's
// work, and writes holdout.json with what they did. The held-out files are the
// test files (isHeldOutFile) that the replayed job's own commits changed: the
// commits on the first-parent line of its pull request's head since Base,
// without merges, so tests its base branch brought in stay out. Holdout copies
// each one the head has over the workspace and removes each one it deleted,
// then runs the command. A replayed job with no merged pull request, or whose
// pull request changed no test file, has none, and nothing runs. Holdout
// returns an error only when it cannot fetch the pull request or write
// holdout.json; tests that fail, or files that cannot be put in place, are a
// result. It removes any holdout.json first, so one left by an earlier step
// never stands for its result.
func Holdout(ctx context.Context, options HoldoutOptions) (runnerv1.Holdout, error) {
	log := options.Log
	if log == nil {
		log = io.Discard
	}
	path := filepath.Join(options.Control, HoldoutFile)
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return runnerv1.Holdout{}, err
	}
	holdout := runnerv1.Holdout{PullRequest: options.PullRequest}
	if options.PullRequest == 0 {
		fmt.Fprintln(log, "The job this eval job replays has no merged pull request, so no tests are held out.")
		return holdout, writeHoldout(path, holdout)
	}
	ref := "refs/pull/" + strconv.Itoa(options.PullRequest) + "/head"
	if _, err := gitOutput(ctx, options.Git, "fetch", "--quiet", "--no-tags", "origin", ref); err != nil {
		return holdout, fmt.Errorf("fetch pull request #%d: %w", options.PullRequest, err)
	}
	head, err := commitOf(ctx, options.Git, "FETCH_HEAD")
	if err != nil {
		return holdout, err
	}
	files, gone, err := heldOutFiles(ctx, options.Git, options.Base, head)
	if err != nil {
		return holdout, err
	}
	if len(files) == 0 {
		fmt.Fprintf(log, "Pull request #%d added no tests, so none are held out.\n", options.PullRequest)
		return holdout, writeHoldout(path, holdout)
	}
	fmt.Fprintf(log, "▸ Held-out tests from pull request #%d (%s): %s\n", options.PullRequest, shortSHA(head), strings.Join(files, ", "))
	if len(gone) > 0 {
		fmt.Fprintf(log, "▸ Removed, as the pull request did: %s\n", strings.Join(gone, ", "))
	}
	holdout.Files, holdout.Command = files, options.Command
	if err := putInPlace(ctx, options.Git, head, files, gone); err != nil {
		holdout.ExitCode, holdout.Output = -1, "The held-out files could not be put in place: "+err.Error()
	} else {
		fmt.Fprintf(log, "▸ %s\n", strings.Join(options.Command, " "))
		holdout.ExitCode, holdout.Output = options.Run(ctx, files)
	}
	holdout.Passed = holdout.ExitCode == 0
	holdout.Output = outputTail(holdout.Output)
	return holdout, writeHoldout(path, holdout)
}

// heldOutFiles lists the held-out files the replayed job's own commits
// changed between base and head: files, which head has, and gone, which it
// deleted. Each list is in order.
func heldOutFiles(ctx context.Context, git Git, base, head string) (files, gone []string, err error) {
	var listed strings.Builder
	if stderr, err := git(ctx, &listed, "log", "--first-parent", "--no-merges", "--format=", "--name-only", "-z", base+".."+head); err != nil {
		return nil, nil, fmt.Errorf("list what the pull request changed since %s: %s", shortSHA(base), firstLine(stderr, err))
	}
	seen := map[string]bool{}
	for file := range strings.SplitSeq(listed.String(), "\x00") {
		if file == "" || seen[file] || !isHeldOutFile(file) {
			continue
		}
		seen[file] = true
		if _, err := gitOutput(ctx, git, "cat-file", "-e", head+":"+file); err != nil {
			gone = append(gone, file)
		} else {
			files = append(files, file)
		}
	}
	slices.Sort(files)
	slices.Sort(gone)
	return files, gone, nil
}

// putInPlace copies files from head over the workspace and removes gone.
func putInPlace(ctx context.Context, git Git, head string, files, gone []string) error {
	if _, err := gitOutput(ctx, git, append([]string{"--literal-pathspecs", "checkout", head, "--"}, files...)...); err != nil {
		return err
	}
	if len(gone) == 0 {
		return nil
	}
	_, err := gitOutput(ctx, git, append([]string{"--literal-pathspecs", "rm", "--quiet", "--force", "--ignore-unmatch", "--"}, gone...)...)
	return err
}

// outputTail is the end of output that a holdout keeps, cut at a character.
func outputTail(output string) string {
	if len(output) <= runnerv1.MaxHoldoutOutput {
		return output
	}
	return strings.ToValidUTF8(output[len(output)-runnerv1.MaxHoldoutOutput:], "")
}

func writeHoldout(path string, holdout runnerv1.Holdout) error {
	if err := holdout.Validate(); err != nil {
		return fmt.Errorf("write %s: %w", HoldoutFile, err)
	}
	body, err := json.MarshalIndent(holdout, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(body, '\n'), 0o600)
}

// ErrNoHoldout means the control directory has no holdout.json.
var ErrNoHoldout = errors.New("the holdout step wrote no holdout.json")

// ReadHoldout reads and strictly checks holdout.json in the control directory.
func ReadHoldout(control string) (runnerv1.Holdout, error) {
	body, err := os.ReadFile(filepath.Join(control, HoldoutFile))
	if errors.Is(err, fs.ErrNotExist) {
		return runnerv1.Holdout{}, ErrNoHoldout
	}
	if err != nil {
		return runnerv1.Holdout{}, err
	}
	return ParseHoldout(body)
}

// ParseHoldout strictly checks the body of a holdout.json: one JSON object
// with no field Holdout does not have, that Holdout.Validate takes.
func ParseHoldout(body []byte) (runnerv1.Holdout, error) {
	var holdout runnerv1.Holdout
	if len(body) > runnerv1.MaxControlFileBytes {
		return holdout, fmt.Errorf("%s is larger than %d KiB", HoldoutFile, runnerv1.MaxControlFileBytes>>10)
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&holdout); err != nil {
		return runnerv1.Holdout{}, fmt.Errorf("%s is not valid JSON: %w", HoldoutFile, err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return runnerv1.Holdout{}, fmt.Errorf("%s must hold one JSON object", HoldoutFile)
	}
	if err := holdout.Validate(); err != nil {
		return runnerv1.Holdout{}, fmt.Errorf("%s: %w", HoldoutFile, err)
	}
	return holdout, nil
}
