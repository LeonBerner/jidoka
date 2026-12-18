//go:build !unix

package splittest

// takeSlot holds no slot where there is no flock: each package keeps to its own processes.
func takeSlot(int) (release func()) { return func() {} }
