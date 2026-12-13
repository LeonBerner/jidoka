package ship

import (
	"path"
	"path/filepath"
	"strings"
)

// testFilePattern is one kind of file that holds tests, by its path: a file
// whose name matches name (a path.Match glob, in lower case) under a folder
// named folder at any depth. An empty name or folder matches any. script
// limits it to JavaScript and TypeScript files.
type testFilePattern struct {
	name, folder string
	script       bool
	// tripwire says the tripwire reads the lines a change adds to such a
	// file for tests it newly skips.
	tripwire bool
	// heldOut says an eval holds such a file out of its eval jobs: their merge
	// gate run copies it from the pull request of the job they replay
	// (Holdout). A kind of file that also holds the code its tests check is
	// not held out, or the copy would hand an eval job the change it is meant
	// to make.
	heldOut bool
}

// testFilePatterns say what a test file is, once, for the tripwire and for an
// eval's held-out tests.
var testFilePatterns = []testFilePattern{
	{name: "*_test.go", tripwire: true, heldOut: true},
	{folder: "testdata", heldOut: true},
	{name: "test_*.py", tripwire: true, heldOut: true},
	{name: "*_test.py", tripwire: true, heldOut: true},
	{name: "*.test.*", tripwire: true, heldOut: true},
	{name: "*.spec.*", tripwire: true, heldOut: true},
	{folder: "__tests__", script: true, tripwire: true, heldOut: true},
	// Rust keeps its unit tests in the file with the code they test.
	{name: "*.rs", tripwire: true},
}

func (p testFilePattern) matches(clean string) bool {
	base := path.Base(clean)
	if p.name != "" {
		if matched, _ := path.Match(p.name, base); !matched {
			return false
		}
	}
	if p.folder != "" && !strings.HasPrefix(clean, p.folder+"/") && !strings.Contains(clean, "/"+p.folder+"/") {
		return false
	}
	return !p.script || isJSFile(base)
}

// testFileOf is the first pattern a file's path matches that use says to
// take, and whether there is one.
func testFileOf(file string, use func(testFilePattern) bool) bool {
	clean := strings.ToLower(filepath.ToSlash(strings.TrimPrefix(file, "./")))
	for _, pattern := range testFilePatterns {
		if use(pattern) && pattern.matches(clean) {
			return true
		}
	}
	return false
}

// isTestFile says the tripwire looks for newly skipped tests in a file.
func isTestFile(file string) bool {
	return testFileOf(file, func(pattern testFilePattern) bool { return pattern.tripwire })
}

// isHeldOutFile says an eval copies a file from the pull request it replays
// onto an eval job's work. A path with a line break is never held out, since
// JIDOKA_HOLDOUT_FILES puts one path on each line.
func isHeldOutFile(file string) bool {
	return !strings.ContainsAny(file, "\n\r\x00") &&
		testFileOf(file, func(pattern testFilePattern) bool { return pattern.heldOut })
}
