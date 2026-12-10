//go:build !linux

package agentrunner

import (
	"errors"
	"syscall"
)

// killProcessesOf fails: steps run as other users only on Linux.
func killProcessesOf(*syscall.Credential) error {
	return errors.New("steps run as other users only on Linux")
}
