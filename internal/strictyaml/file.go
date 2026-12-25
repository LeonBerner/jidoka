package strictyaml

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const maxFileBytes = 1 << 20

func DecodeFile(path string, target any) error {
	body, err := readFile(path)
	if err != nil {
		return fmt.Errorf("read config %q: %w", path, err)
	}
	return Decode(path, body, target)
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
