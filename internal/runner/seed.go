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

// Nothing is ever copied back, and no step gets the real home.
type HomeSeed struct {
	From string
	Copy []string
}

// Claude Code and agy keep their logins in the macOS keychain, and take a token
// from the runner's environment instead (docs/credentials.md).
var loginFiles = []string{
	".codex/auth.json",
	".pi/agent/auth.json",
}

const maxSeedBytes = 64 << 20

// seedHome refuses a symbolic link, or anything that is neither a regular file
// nor a directory, at any depth. It never follows a link out of the home.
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

// It opens source without following a link and checks that it opened the file
// it looked at, so a swap in between is refused. The copy keeps only the owner's
// execute bit, which skills' scripts need.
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
