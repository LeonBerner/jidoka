package rexrunner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func (c *Connector) tabFile(runID string) string {
	return filepath.Join(c.dataDirectory, "tabs", runID+".json")
}

func (c *Connector) remember(runID string, opened tab) error {
	body, err := json.Marshal(opened)
	if err != nil {
		return err
	}
	path := c.tabFile(runID)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, body, 0o600)
}

func (c *Connector) forget(runID string) { _ = os.Remove(c.tabFile(runID)) }

func (c *Connector) SweepOrphans(ctx context.Context, log io.Writer) error {
	files, err := filepath.Glob(c.tabFile("*"))
	if err != nil {
		return err
	}
	var failures []error
	for _, path := range files {
		runID := strings.TrimSuffix(filepath.Base(path), ".json")
		if err := c.sweep(ctx, path); err != nil {
			failures = append(failures, fmt.Errorf("close the tab of run %s: %w", runID, err))
			continue
		}
		c.forget(runID)
		fmt.Fprintf(log, "jidoka: closed the tab of run %s, which an earlier runner left\n", runID)
	}
	return errors.Join(failures...)
}

func (c *Connector) sweep(ctx context.Context, path string) error {
	body, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var left tab
	if err := json.Unmarshal(body, &left); err != nil {
		return err
	}
	for _, each := range c.hosts.all {
		if each.RexHost.Server != left.Server {
			continue
		}
		err := each.server.Close(ctx, left)
		if errors.Is(err, errNotFound) || errors.Is(err, errStopped) {
			return nil
		}
		return err
	}
	return fmt.Errorf("rex.hosts no longer has %s", left.Server)
}
