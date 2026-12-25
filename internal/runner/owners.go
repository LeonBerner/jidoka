package runner

import (
	"context"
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
	stopAttempts    = 50
	stopPause       = 100 * time.Millisecond
	stopLimit       = 30 * time.Second
)

var validOwner = regexp.MustCompile(`^owner_[0-9a-f]{32}$`)

// OwnerRecord outlives the runner, so a runner that starts after a crash can
// find the processes the run left.
type OwnerRecord struct{ path string }

func NewOwnerRecord(dataDirectory, runID string) (*OwnerRecord, error) {
	directory := filepath.Join(dataDirectory, "runs", runID)
	if err := createDurableDirectory(directory); err != nil {
		return nil, fmt.Errorf("create run directory: %w", err)
	}
	return OwnerRecordIn(directory), nil
}

func OwnerRecordIn(runDirectory string) *OwnerRecord {
	return &OwnerRecord{path: filepath.Join(runDirectory, ownerRecordFile)}
}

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

// A process that dropped its marker is found only through one that kept it: the
// marker is cleanup ownership, not a sandbox. An error means that processes can
// be left, also when the context or the limit ends the search.
func (r *OwnerRecord) Stop(ctx context.Context, users []*syscall.Credential) error {
	return r.stop(ctx, users, stopLimit)
}

func (r *OwnerRecord) stop(ctx context.Context, users []*syscall.Credential, limit time.Duration) error {
	markers, err := r.markers()
	if err != nil || len(markers) == 0 {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	var killErr error
	for attempt := range stopAttempts {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return errors.Join(fmt.Errorf("stop the processes of the run: %w", ctx.Err()), killErr)
			case <-time.After(stopPause):
			}
		}
		var owned []int
		for _, user := range users {
			found, err := ownedProcesses(ctx, user, markers)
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
