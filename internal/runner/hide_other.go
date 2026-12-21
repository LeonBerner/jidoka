//go:build !linux

package runner

// HideFromSteps does nothing here: Docker and Kubernetes run their steps on
// Linux.
func HideFromSteps() error { return nil }
