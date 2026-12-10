package runner

import (
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
)

// openControlRoot opens a step's control directory. The runner works in it
// outside any sandbox, and as root when steps run as another user, while a
// step's leftover processes may still be changing it. So it opens the
// directory without following a link, and checks what it opened rather than
// what the path named a moment before. Through the returned os.Root no link
// leads out of the directory.
func openControlRoot(directory string) (*os.Root, error) {
	before, err := os.Lstat(directory)
	if err != nil {
		return nil, err
	}
	if !before.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", directory)
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, err
	}
	opened, err := root.Stat(".")
	if err == nil && !os.SameFile(before, opened) {
		err = fmt.Errorf("%s changed while it was opened", directory)
	}
	if err != nil {
		root.Close()
		return nil, err
	}
	return root, nil
}

// readControlBytes reads one file a step left in its control directory, or
// returns nil when there is none. It opens the file through openControlRoot
// and checks what it opened. A file over limit bytes, or one that is not a
// regular file, is an error.
func readControlBytes(directory, name string, limit int64) ([]byte, error) {
	root, err := openControlRoot(directory)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	file, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		if info, statErr := root.Lstat(name); statErr == nil && !info.Mode().IsRegular() {
			return nil, fmt.Errorf("%s is not a regular file", name)
		}
		return nil, fmt.Errorf("open %s: %w", name, err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", name)
	}
	body, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > limit {
		return nil, fmt.Errorf("%s is larger than %d bytes", name, limit)
	}
	return body, nil
}

// writeControlFile writes a new file into a step's control directory, owned
// by user, or by the runner when user is nil. Whatever a step left at name is
// removed first and the file is made new, so a link a step planted there is
// never followed.
func writeControlFile(directory, name string, body []byte, user *syscall.Credential) error {
	root, err := openControlRoot(directory)
	if err != nil {
		return err
	}
	defer root.Close()
	if err := root.Remove(name); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if user != nil {
		err = file.Chown(int(user.Uid), int(user.Gid))
	}
	if err == nil {
		_, err = file.Write(body)
	}
	return errors.Join(err, file.Close())
}

// removeControlFile removes a file from a step's control directory, if it is
// there.
func removeControlFile(directory, name string) {
	if root, err := openControlRoot(directory); err == nil {
		_ = root.Remove(name)
		root.Close()
	}
}
