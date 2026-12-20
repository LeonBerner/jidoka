//go:build !unix

package prometheus

func processFigures() []figure { return nil }
