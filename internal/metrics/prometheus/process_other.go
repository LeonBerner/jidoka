//go:build !unix

package prometheus

// processFigures has nothing to read where there is no getrusage.
func processFigures() []figure { return nil }
