package runner

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/harness"
	"github.com/LeonBerner/jidoka/internal/ship"
)

// openControlRoot opens a step's control directory. The runner works in it
// outside any sandbox, and as root when steps run as another user. A step's
// leftover processes may still change it at that time. So it opens the
// directory without following a link, and checks what it opened rather than
// what the path named a moment before. Through the returned os.Root no link
// leads out of the directory.
func openControlRoot(directory string) (*os.Root, error) {
	before, err := os.Lstat(directory)
	if err != nil {
		return nil, err
	}
	if !before.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", directory)
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, err
	}
	opened, err := root.Stat(".")
	if err == nil && !os.SameFile(before, opened) {
		err = fmt.Errorf("%s changed while it was opened", directory)
	}
	if err != nil {
		root.Close()
		return nil, err
	}
	return root, nil
}

// readControlBytes reads one file a step left in its control directory, or
// returns nil when there is none. It opens the file through openControlRoot
// and checks what it opened. A file over limit bytes, or one that is not a
// regular file, is an error.
func readControlBytes(directory, name string, limit int64) ([]byte, error) {
	root, err := openControlRoot(directory)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	file, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		if info, statErr := root.Lstat(name); statErr == nil && !info.Mode().IsRegular() {
			return nil, fmt.Errorf("%s is not a regular file", name)
		}
		return nil, fmt.Errorf("open %s: %w", name, err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", name)
	}
	body, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > limit {
		return nil, fmt.Errorf("%s is larger than %d bytes", name, limit)
	}
	return body, nil
}

// writeControlFile writes a new file into a step's control directory, owned
// by user, or by the runner when user is nil. Whatever a step left at name is
// removed first and the file is made new, so a link a step planted there is
// never followed.
func writeControlFile(directory, name string, body []byte, user *syscall.Credential) error {
	root, err := openControlRoot(directory)
	if err != nil {
		return err
	}
	defer root.Close()
	if err := root.Remove(name); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if user != nil {
		err = file.Chown(int(user.Uid), int(user.Gid))
	}
	if err == nil {
		_, err = file.Write(body)
	}
	return errors.Join(err, file.Close())
}

func removeControlFile(directory, name string) {
	if root, err := openControlRoot(directory); err == nil {
		_ = root.Remove(name)
		root.Close()
	}
}

// runRoute is the route the run's agent left in route.json, read the way
// every control file is, or nil when it left none.
func runRoute(control string) *runnerv1.Route {
	body, err := readControlBytes(control, ship.RouteFile, runnerv1.MaxControlFileBytes)
	if err != nil {
		return &runnerv1.Route{Invalid: err.Error()}
	}
	if body == nil {
		return nil
	}
	route := ship.ReportRoute(body)
	return &route
}

// runHoldout is the holdout.json jidoka holdout left, or nil when it left none
// or none that is valid. It is read the way every control file is, and
// checked by ship.ParseHoldout.
func runHoldout(control string) *runnerv1.Holdout {
	body, err := readControlBytes(control, ship.HoldoutFile, runnerv1.MaxControlFileBytes)
	if err != nil || body == nil {
		return nil
	}
	holdout, err := ship.ParseHoldout(body)
	if err != nil {
		return nil
	}
	return &holdout
}

// heldPush is the push-held.json jidoka push left when it held the step's
// push, or nil when the step left none or none that is valid. It is read the
// way every control file is, and checked by ship.ParsePushHeld.
func heldPush(control string) *runnerv1.PushHeld {
	body, err := readControlBytes(control, runnerv1.PushHeldFile, runnerv1.MaxControlFileBytes)
	if err != nil || body == nil {
		return nil
	}
	held, err := ship.ParsePushHeld(body)
	if err != nil {
		return nil
	}
	return &held
}

// savedPatch is the change a step saved in the control directory because it
// could not push it, or nil. The workspace is removed after the run, so this is
// the only copy. A patch over runnerv1.MaxPatchBytes, or one that is not a
// regular file, is not kept.
func savedPatch(control string) []byte {
	body, err := readControlBytes(control, runnerv1.PatchFile, runnerv1.MaxPatchBytes)
	if err != nil || len(body) == 0 {
		return nil
	}
	return body
}

// stepUsage reads what the step's agent reported, which jidoka agent
// leaves in the control directory. The report holds its tokens and cost, and
// the agent, harness and model that ran, with their times and tool calls. It removes the
// file so the next step starts without it. A missing or unreadable file reports
// none, and agents that cannot be decoded do not cost the step its tokens and cost.
// It returns the usage limit an agent of the step reported, if any.
func stepUsage(control string, entry *runnerv1.StageResult) *runnerv1.UsageLimit {
	body, err := readControlBytes(control, harness.UsageFile, maxUsageFile)
	removeControlFile(control, harness.UsageFile)
	if err != nil || len(body) == 0 {
		return nil
	}
	var usage struct {
		harness.Usage
		// Agents hides Usage.Agents, so that reading the totals does not depend on it.
		Agents json.RawMessage `json:"agents"`
	}
	if json.Unmarshal(body, &usage) != nil {
		return nil
	}
	if json.Unmarshal(usage.Agents, &entry.Agents) != nil {
		entry.Agents = nil
	}
	if usage.Tokens < 0 || usage.Cost < 0 {
		return usage.UsageLimit
	}
	// A harness that reports no cost leaves it unknown, not free, whether or
	// not it reported tokens.
	entry.CostUnknown = usage.CostUnknown
	if usage.Tokens == 0 && usage.Cost == 0 {
		return usage.UsageLimit
	}
	entry.Tokens = &usage.Tokens
	if usage.Cost > 0 || !usage.CostUnknown {
		entry.Cost = &usage.Cost
	}
	return usage.UsageLimit
}

func finalReport(directory string) (*runnerv1.Report, error) {
	summary, err := readControlFile(directory, "result.md")
	if err != nil {
		return nil, err
	}
	if summary == "" {
		summary = defaultSummary
	}
	return &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: summary}, nil
}

// A missing file is empty.
func readControlFile(directory, name string) (string, error) {
	body, err := readControlBytes(directory, name, maxControlFile)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(body)), nil
}

// causeReader reads the check-cause.json the agent of a run PR Steward sent to
// fix a failed check left, after each step. It says once in the run's log why
// a file is not valid, and the run then goes on to fix the check.
type causeReader struct{ noted bool }

// after returns the cause that ends the run: a valid one that is not a
// regression. A missing file, an invalid one and a regression return nil.
func (r *causeReader) after(control string, log *eventLog) *runnerv1.CheckCause {
	body, err := readControlBytes(control, runnerv1.CheckCauseFile, runnerv1.MaxControlFileBytes)
	if err == nil && body == nil {
		return nil
	}
	var cause runnerv1.CheckCause
	if err == nil {
		cause, err = ship.ParseCheckCause(body)
	}
	if err != nil {
		if !r.noted {
			r.noted = true
			_ = log.appendOutput("stderr", []byte("jidoka: "+err.Error()+"; the run goes on to fix the check\n"))
		}
		return nil
	}
	if cause.Cause == runnerv1.CauseRegression {
		return nil
	}
	return &cause
}

// causeSummary is the result of a run that a cause ended.
func causeSummary(check string, cause runnerv1.CheckCause) string {
	return fmt.Sprintf("Check %q: %s. %s Nothing was pushed.", check, strings.ReplaceAll(cause.Cause, "_", " "), cause.Evidence)
}
