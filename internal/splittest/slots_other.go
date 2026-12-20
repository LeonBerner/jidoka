//go:build !unix

package splittest

func takeSlot(int) (release func()) { return func() {} }
