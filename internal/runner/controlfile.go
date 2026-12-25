package runner

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
	"syscall"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/harness"
	"github.com/LeonBerner/jidoka/internal/step/contract"
)

// The runner works in the control directory outside any sandbox, and as root
// when steps run as another user. A step's leftover processes may still change
// it. So it opens the directory without following a link, and checks what it
// opened rather than what the path named a moment before.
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

// OpenRegular opens the regular file at name, which a step can write. It never
// blocks on a FIFO, and refuses a link in any part of name. An os.Root follows
// links that stay inside it.
func OpenRegular(root *os.Root, name string) (*os.File, error) {
	file, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		if info, statErr := root.Lstat(name); statErr == nil && !info.Mode().IsRegular() {
			return nil, fmt.Errorf("%s is not a regular file", name)
		}
		return nil, err
	}
	if err := checkOpened(root, name, file); err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}

func checkOpened(root *os.Root, name string, file *os.File) error {
	opened, err := file.Stat()
	if err != nil {
		return err
	}
	if !opened.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", name)
	}
	if path.Dir(name) == "." {
		return nil
	}
	for parent := path.Dir(name); parent != "."; parent = path.Dir(parent) {
		info, err := root.Lstat(parent)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("%s goes through %s, which is not a directory", name, parent)
		}
	}
	// The parents were checked after the open, so the name must still lead to
	// the opened file.
	if named, err := root.Lstat(name); err != nil {
		return err
	} else if !os.SameFile(named, opened) {
		return fmt.Errorf("%s changed while it was opened", name)
	}
	return nil
}

// ReadRegular reads a file that OpenRegular opens, up to limit bytes.
func ReadRegular(root *os.Root, name string, limit int64) ([]byte, error) {
	file, err := OpenRegular(root, name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	body, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > limit {
		return nil, fmt.Errorf("%s is larger than %d bytes", name, limit)
	}
	return body, nil
}

func readControlBytes(directory, name string, limit int64) ([]byte, error) {
	root, err := openControlRoot(directory)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	body, err := ReadRegular(root, name, limit)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return body, err
}

// Whatever a step left at name is removed first, so a link a step planted there
// is never followed.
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

func runRoute(control string) *runnerv1.Route {
	body, err := readControlBytes(control, contract.RouteFile, runnerv1.MaxControlFileBytes)
	if err != nil {
		return &runnerv1.Route{Invalid: err.Error()}
	}
	if body == nil {
		return nil
	}
	route := contract.ReportRoute(body)
	return &route
}

func runHoldout(control string) *runnerv1.Holdout {
	body, err := readControlBytes(control, contract.HoldoutFile, runnerv1.MaxControlFileBytes)
	if err != nil || body == nil {
		return nil
	}
	holdout, err := contract.ParseHoldout(body)
	if err != nil {
		return nil
	}
	return &holdout
}

func heldPush(control string) *runnerv1.PushHeld {
	body, err := readControlBytes(control, contract.PushHeldFile, runnerv1.MaxControlFileBytes)
	if err != nil || body == nil {
		return nil
	}
	held, err := contract.ParsePushHeld(body)
	if err != nil {
		return nil
	}
	return &held
}

func savedPatch(control string) []byte {
	body, err := readControlBytes(control, contract.PatchFile, runnerv1.MaxPatchBytes)
	if err != nil || len(body) == 0 {
		return nil
	}
	return body
}

func stepUsage(control string, entry *runnerv1.StageResult) *runnerv1.UsageLimit {
	body, err := readControlBytes(control, contract.UsageFile, maxUsageFile)
	removeControlFile(control, contract.UsageFile)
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

// totals adds up the tokens and cost the stages reported. It returns nil for
// each that no stage reported.
func totals(stages []runnerv1.StageResult) (*int64, *float64) {
	var tokens *int64
	var cost *float64
	for _, stage := range stages {
		if stage.Tokens != nil {
			if tokens == nil {
				tokens = new(int64)
			}
			*tokens += *stage.Tokens
		}
		if stage.Cost != nil {
			if cost == nil {
				cost = new(float64)
			}
			*cost += *stage.Cost
		}
	}
	return tokens, cost
}

func finalReport(directory string) (*runnerv1.Report, error) {
	summary, err := readControlFile(directory, contract.ResultFile)
	if err != nil {
		return nil, err
	}
	if summary == "" {
		summary = defaultSummary
	}
	return &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: summary}, nil
}

func readControlFile(directory, name string) (string, error) {
	body, err := readControlBytes(directory, name, maxControlFile)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(body)), nil
}

type causeReader struct{ noted bool }

func (r *causeReader) after(control string, log *eventLog) *runnerv1.CheckCause {
	body, err := readControlBytes(control, contract.CheckCauseFile, runnerv1.MaxControlFileBytes)
	if err == nil && body == nil {
		return nil
	}
	var cause runnerv1.CheckCause
	if err == nil {
		cause, err = contract.ParseCheckCause(body)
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

func causeSummary(check string, cause runnerv1.CheckCause) string {
	return fmt.Sprintf("Check %q: %s. %s Nothing was pushed.", check, strings.ReplaceAll(cause.Cause, "_", " "), cause.Evidence)
}
