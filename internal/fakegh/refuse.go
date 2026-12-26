package fakegh

import (
	"os"
	"path/filepath"
	"strings"
)

// Refuse is for a TestMain. It puts a gh on PATH that reports each call and fails, so no test uses the login
// of a person.
func Refuse(directory, report string) error {
	bin, err := os.MkdirTemp(directory, "no-gh-")
	if err != nil {
		return err
	}
	quoted := "'" + strings.ReplaceAll(report, "'", `'\''`) + "'"
	script := "#!/bin/sh\nprintf 'a test without a fake called gh %s\\n' \"$*\" >> " + quoted + "\necho 'a test must not call the real gh' >&2\nexit 1\n"
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(script), 0o755); err != nil {
		return err
	}
	return os.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}
