package agentrunner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"syscall"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/runner"
)

const (
	runnerLockFile = "runner.lock"
	lostRunError   = "the runner restarted and lost this run"
	// maxLostReports is how many lost runs are reported at once, within the
	// 16 messages of a stream the control plane answers at a time.
	maxLostReports = 8
)

var errDataDirectoryInUse = errors.New("another local runner, or jidoka runner check, is using it")

// Every run found in the data directory at start counts as lost, so two runners
// that share one would stop each other's runs.
func (l *Local) Lock() (io.Closer, error) {
	directory := l.config.DataDirectory
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return nil, fmt.Errorf("data_directory: %w", err)
	}
	file, err := os.OpenFile(filepath.Join(directory, runnerLockFile), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("data_directory: %w", err)
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = file.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			err = errDataDirectoryInUse
		}
		return nil, fmt.Errorf("data_directory: lock %s: %w", directory, err)
	}
	return file, nil
}

// RecoverLost must run under Lock, before the runner takes a run.
func (l *Local) RecoverLost(ctx context.Context, report func(context.Context, runnerv1.Completion) error, log io.Writer) {
	lines := &lineLog{out: log}
	lost, err := runIDsIn(filepath.Join(l.config.DataDirectory, "runs"))
	if err != nil {
		lines.printf("jidoka: warning: could not look for lost runs: %v\n", err)
		return
	}
	// The processes of every lost run stop before any is reported, so a slow
	// report cannot let one run's leftovers overlap its replacement.
	var stopped []string
	for i, runID := range lost {
		if ctx.Err() != nil {
			lines.printf("jidoka: warning: kept %d lost runs for the next start: %v\n", len(lost)-i, ctx.Err())
			break
		}
		if err := runner.OwnerRecordIn(l.runDirectory(runID)).Stop(ctx, l.users); err != nil {
			lines.printf("jidoka: warning: kept lost run %s: could not stop its processes: %v\n", runID, err)
			continue
		}
		stopped = append(stopped, runID)
	}
	var reports sync.WaitGroup
	slots := make(chan struct{}, maxLostReports)
	for _, runID := range stopped {
		slots <- struct{}{}
		reports.Go(func() {
			defer func() { <-slots }()
			if err := report(ctx, runnerv1.Completion{RunID: runID, State: runner.StateCancelled, Error: lostRunError}); err != nil {
				lines.printf("jidoka: warning: kept lost run %s: could not report it: %v\n", runID, err)
				return
			}
			// The run's own directory goes last: while it is there, the next
			// start finds the run again.
			err := runner.RemoveAll(l.workDirectory(runID))
			if err == nil {
				err = runner.RemoveAll(l.runDirectory(runID))
			}
			if err != nil {
				lines.printf("jidoka: warning: reported lost run %s, but could not remove its files: %v\n", runID, err)
				return
			}
			lines.printf("jidoka: reported run %s, which an earlier runner lost, and removed its files\n", runID)
		})
	}
	reports.Wait()
	l.sweepWork(lines)
}

func (l *Local) sweepWork(log *lineLog) {
	stray, err := runIDsIn(filepath.Join(l.config.DataDirectory, "work"))
	if err != nil {
		log.printf("jidoka: warning: could not look for stray workspaces: %v\n", err)
		return
	}
	for _, runID := range stray {
		if _, err := os.Lstat(l.runDirectory(runID)); !errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err := runner.RemoveAll(l.workDirectory(runID)); err != nil {
			log.printf("jidoka: warning: could not remove the stray workspace of run %s: %v\n", runID, err)
		}
	}
}

func (l *Local) runDirectory(runID string) string {
	return filepath.Join(l.config.DataDirectory, "runs", runID)
}

func (l *Local) workDirectory(runID string) string {
	return filepath.Join(l.config.DataDirectory, "work", runID)
}

func runIDsIn(directory string) ([]string, error) {
	entries, err := os.ReadDir(directory)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	var runIDs []string
	for _, entry := range entries {
		if entry.IsDir() && runnerv1.ValidRunID(entry.Name()) {
			runIDs = append(runIDs, entry.Name())
		}
	}
	return runIDs, nil
}

type lineLog struct {
	mu  sync.Mutex
	out io.Writer
}

func (l *lineLog) printf(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	fmt.Fprintf(l.out, format, args...)
}
