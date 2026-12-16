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
	// lostRunError is why a lost run ended, on its job's page.
	lostRunError = "the runner restarted and lost this run"
	// maxLostReports is how many lost runs are reported at once, within the
	// 16 messages of a stream the control plane answers at a time.
	maxLostReports = 8
)

// errDataDirectoryInUse says another process holds the data directory's lock.
var errDataDirectoryInUse = errors.New("another local runner, or jidoka runner check, is using it")

// Lock takes the data directory for this process until the returned file is
// closed. Every run found there when the runner starts counts as lost, so two
// runners that shared one would stop each other's runs. The kernel drops the
// lock when its holder dies, so a crash leaves none behind.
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

// RecoverLost deals with the runs a runner that died left in the data
// directory: it stops their processes, reports each as cancelled, which the
// control plane retries as a lost runner, and removes their files. A run whose
// processes may still be running, or that could not be reported, keeps its
// files for the next start. It must run before the runner takes a run, under
// Lock.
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
	for _, runID := range lost {
		if err := runner.OwnerRecordIn(l.runDirectory(runID)).Stop(l.users); err != nil {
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
			if err := report(ctx, runnerv1.Completion{RunID: runID, State: string(runner.StateCancelled), Error: lostRunError}); err != nil {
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

// sweepWork removes each run's directory in work/ that has none in runs/.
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

// runIDsIn lists the entries of directory named after a run.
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

// lineLog writes whole lines from several goroutines.
type lineLog struct {
	mu  sync.Mutex
	out io.Writer
}

func (l *lineLog) printf(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	fmt.Fprintf(l.out, format, args...)
}
