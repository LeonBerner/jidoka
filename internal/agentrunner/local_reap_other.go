//go:build !linux

package agentrunner

import (
	"errors"
	"syscall"
)

func killProcessesOf(*syscall.Credential) error {
	return errors.New("steps run as other users only on Linux")
}
