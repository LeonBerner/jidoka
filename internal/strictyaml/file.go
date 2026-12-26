package strictyaml

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const maxFileBytes = 1 << 20

func DecodeFile(path string, target any) error {
	body, err := readFile(path)
	if err != nil {
		if link := BrokenLink(path); link != nil {
			err = link
		}
		return fmt.Errorf("read config %q: %w", path, err)
	}
	return Decode(path, body, target)
}

// DecodeOptionalFile leaves target as it is when nothing has the name path, and refuses a broken link.
func DecodeOptionalFile(path string, target any) error {
	folder := filepath.Dir(path)
	if absent(path) && (absent(folder) || leadsSomewhere(folder)) {
		return nil
	}
	return DecodeFile(path, target)
}

// BrokenLink is an error when path is a link to a file that does not exist.
func BrokenLink(path string) error {
	target, err := os.Readlink(path)
	if err != nil {
		return nil
	}
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return fmt.Errorf("%s is a link to %s, which does not exist", path, target)
}

func absent(path string) bool {
	_, err := os.Lstat(path)
	return errors.Is(err, fs.ErrNotExist)
}

func leadsSomewhere(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func readFile(path string) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	body, err := io.ReadAll(io.LimitReader(file, maxFileBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxFileBytes {
		return nil, fmt.Errorf("file exceeds %d bytes", maxFileBytes)
	}
	return body, nil
}

// Path is the absolute path that a file in folder means by written. A ~ is the home of the person.
func Path(written, folder string) (string, error) {
	path, err := expandHome(written)
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(path) && folder != "" {
		path = filepath.Join(folder, path)
	}
	absPath, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return filepath.Clean(absPath), nil
}

func expandHome(path string) (string, error) {
	if path == "~" || strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("find user home directory: %w", err)
		}
		if path == "~" {
			return home, nil
		}
		return filepath.Join(home, filepath.FromSlash(strings.TrimPrefix(path, "~/"))), nil
	}
	return path, nil
}
