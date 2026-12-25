package rexrunner

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/LeonBerner/jidoka/internal/runner"
)

const (
	holdFile     = "hold"
	keepExchange = time.Hour
	newExchange  = time.Minute
)

func (e Exchange) Hold() (io.Closer, error) {
	file, err := os.OpenFile(filepath.Join(e.directory, holdFile), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open the exchange of the run: %w", err)
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("another process has this run: %w", err)
	}
	return file, nil
}

func SweepExchanges(home string, log io.Writer) {
	found, _ := filepath.Glob(filepath.Join(home, exchangePrefix+"*"))
	for _, path := range found {
		exchange, err := OpenExchange(home, strings.TrimPrefix(filepath.Base(path), exchangePrefix))
		if err != nil {
			continue
		}
		// Hold can write a file, which makes the directory new again.
		age := exchange.age()
		// Another run can be about to take the hold of a new exchange.
		if age < newExchange {
			continue
		}
		held, err := exchange.Hold()
		if err != nil {
			continue
		}
		if err := exchange.sweep(age >= keepExchange); err != nil {
			fmt.Fprintf(log, "jidoka: warning: could not clean up after run %s: %v\n", exchange.runID, err)
		}
		_ = held.Close()
	}
}

func (e Exchange) sweep(remove bool) error {
	left := runner.OwnerRecordIn(filepath.Join(e.DataDirectory(), "runs", e.runID))
	if err := left.Stop([]*syscall.Credential{nil}); err != nil {
		return err
	}
	if !remove {
		return nil
	}
	return e.Remove()
}

func (e Exchange) age() time.Duration {
	info, err := os.Stat(e.directory)
	if err != nil {
		return 0
	}
	return time.Since(info.ModTime())
}
