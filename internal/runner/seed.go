package runner

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// HomeSeed is where a run's private home gets its logins from. The runner
// copies from the user's real home once, before the first step and outside
// any sandbox. Nothing is ever copied back, and no step gets the real home.
type HomeSeed struct {
	// From is the user's real home.
	From string
	// Copy lists paths below From that are copied in as well as the login
	// files every harness needs. Each is a regular file or a directory of
	// them.
	Copy []string
}

// loginFiles are the only files copied without being asked for, relative to
// the home. A harness that keeps its login elsewhere has none here: Claude
// Code and agy keep it in the macOS keychain, and take a token from the
// runner's environment instead (docs/credentials.md).
var loginFiles = []string{
	// Codex: $CODEX_HOME/auth.json, with CODEX_HOME defaulting to ~/.codex.
	".codex/auth.json",
	// Pi: <agent dir>/auth.json, with the agent directory defaulting to ~/.pi/agent.
	".pi/agent/auth.json",
}

// maxSeedBytes caps what one run copies, so a path listed by mistake, such as
// a whole library directory, fails fast instead of filling the disk.
const maxSeedBytes = 64 << 20

// seedHome copies the login files and the listed paths into home. A login
// file that is missing is skipped, since a user has the harnesses they use. A
// listed path that is missing is an error. Anything that is a symbolic link,
// or neither a regular file nor a directory, is refused, however deep: the
// runner copies contents and never follows a link out of the home.
func seedHome(seed HomeSeed, home string) error {
	from, err := filepath.EvalSymlinks(seed.From)
	if err != nil {
		return fmt.Errorf("login: find the user's home directory: %w", err)
	}
	budget := int64(maxSeedBytes)
	for _, relative := range loginFiles {
		if err := copyFromHome(from, home, relative, &budget); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("login: copy ~/%s: %w", relative, err)
		}
	}
	for _, relative := range seed.Copy {
		if filepath.Clean(relative) == "." || !filepath.IsLocal(relative) {
			return fmt.Errorf("login: copy ~/%s: not a path below the home directory", relative)
		}
		if err := copyFromHome(from, home, relative, &budget); err != nil {
			return fmt.Errorf("login: copy ~/%s: %w", relative, err)
		}
	}
	return nil
}

// copyFromHome copies from/relative to to/relative. Every part of the path
// below from must be a real directory, and the last a file or directory.
func copyFromHome(from, to, relative string, budget *int64) error {
	source := from
	var info os.FileInfo
	for _, part := range strings.Split(filepath.ToSlash(filepath.Clean(relative)), "/") {
		source = filepath.Join(source, part)
		var err error
		if info, err = os.Lstat(source); err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%s is a symbolic link, and only contents are copied", source)
		}
	}
	return copyEntry(source, filepath.Join(to, relative), info, budget)
}

func copyEntry(source, target string, info os.FileInfo, budget *int64) error {
	switch {
	case info.Mode()&os.ModeSymlink != 0:
		return fmt.Errorf("%s is a symbolic link, and only contents are copied", source)
	case info.IsDir():
		if err := os.MkdirAll(target, 0o700); err != nil {
			return err
		}
		entries, err := os.ReadDir(source)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			child, err := entry.Info()
			if err != nil {
				return err
			}
			if err := copyEntry(filepath.Join(source, entry.Name()), filepath.Join(target, entry.Name()), child, budget); err != nil {
				return err
			}
		}
		return nil
	case info.Mode().IsRegular():
		return copyFile(source, target, info, budget)
	default:
		return fmt.Errorf("%s is not a regular file or a directory", source)
	}
}

// copyFile copies one file's contents. It opens source without following a
// link and checks that it opened the file it looked at, so a swap in between
// is refused. The copy is private to the run's user, and keeps only the
// owner's execute bit, which skills' scripts need.
func copyFile(source, target string, info os.FileInfo, budget *int64) error {
	in, err := os.OpenFile(source, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer in.Close()
	opened, err := in.Stat()
	if err != nil {
		return err
	}
	if !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		return fmt.Errorf("%s changed while it was copied", source)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return err
	}
	out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_TRUNC|syscall.O_NOFOLLOW, 0o600|opened.Mode()&0o100)
	if err != nil {
		return err
	}
	written, err := io.Copy(out, io.LimitReader(in, *budget+1))
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if *budget -= written; *budget < 0 {
		return fmt.Errorf("more than %d MiB to copy; list a smaller path", maxSeedBytes>>20)
	}
	return nil
}
