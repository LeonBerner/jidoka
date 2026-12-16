package runner

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

const (
	ownerRecordFile = "process-owners"
	// stopAttempts and stopPause bound how long Stop waits for killed
	// processes to be gone.
	stopAttempts = 50
	stopPause    = 100 * time.Millisecond
)

var validOwner = regexp.MustCompile(`^owner_[0-9a-f]{32}$`)

// OwnerRecord is the file in a run's directory that holds the owner marker of
// each process the run started, one per line. It outlives the runner, so one
// that starts after a crash can find the processes the run left.
type OwnerRecord struct{ path string }

// NewOwnerRecord makes the directory of a run, runs/<run id>, and returns the
// record in it.
func NewOwnerRecord(dataDirectory, runID string) (*OwnerRecord, error) {
	directory := filepath.Join(dataDirectory, "runs", runID)
	if err := createDurableDirectory(directory); err != nil {
		return nil, fmt.Errorf("create run directory: %w", err)
	}
	return OwnerRecordIn(directory), nil
}

// OwnerRecordIn is the record of the run whose directory is runDirectory.
func OwnerRecordIn(runDirectory string) *OwnerRecord {
	return &OwnerRecord{path: filepath.Join(runDirectory, ownerRecordFile)}
}

// add writes marker to disk. A nil record keeps none.
func (r *OwnerRecord) add(marker string) error {
	if r == nil {
		return nil
	}
	file, err := os.OpenFile(r.path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("record process owner: %w", err)
	}
	_, err = file.WriteString(marker + "\n")
	if err := errors.Join(err, file.Sync(), file.Close()); err != nil {
		return fmt.Errorf("record process owner: %w", err)
	}
	return syncDirectory(filepath.Dir(r.path))
}

// markers are the recorded markers, or none when the run started no process.
func (r *OwnerRecord) markers() (map[string]bool, error) {
	body, err := os.ReadFile(r.path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	markers := map[string]bool{}
	for line := range strings.Lines(string(body)) {
		marker, whole := strings.CutSuffix(line, "\n")
		if !whole || !validOwner.MatchString(marker) {
			return nil, fmt.Errorf("%s is malformed", r.path)
		}
		markers[marker] = true
	}
	return markers, nil
}

// Stop kills the processes the run left and returns once none carries one of
// its markers. users are the OS users its steps can have run as, where nil is
// the runner's own. A process that dropped its marker is found only through
// one that kept it: the marker is cleanup ownership, not a sandbox.
func (r *OwnerRecord) Stop(users []*syscall.Credential) error {
	markers, err := r.markers()
	if err != nil || len(markers) == 0 {
		return err
	}
	var killErr error
	for attempt := range stopAttempts {
		if attempt > 0 {
			time.Sleep(stopPause)
		}
		var owned []int
		for _, user := range users {
			found, err := ownedProcesses(user, markers)
			if err != nil {
				return err
			}
			owned = append(owned, found...)
		}
		if len(owned) == 0 {
			return nil
		}
		if killErr, err = killFamilies(owned); err != nil {
			return err
		}
	}
	return errors.Join(errors.New("processes of the run are still running after SIGKILL"), killErr)
}
