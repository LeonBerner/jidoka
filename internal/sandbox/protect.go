package sandbox

import "syscall"

const dataVolume = "/System/Volumes/Data"

type ClosedRead struct{ Path, Protected string }

func Follow(path string) (resolved string, links []string, err error) { return path, nil, nil }

func (o Options) ClosedReads() []ClosedRead { return nil }

func (o Options) Conflict(string) string { return "" }

func usual(path string) string { return path }

func closedAbove(string, *syscall.Credential) string { return "" }
