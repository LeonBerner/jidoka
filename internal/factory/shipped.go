package factory

import (
	"fmt"
	"io/fs"
	"strings"
	"testing/fstest"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	tsuneexamples "github.com/LeonBerner/tsune/examples"
	tsuneskills "github.com/LeonBerner/tsune/skills"
)

// manifestName is a file that an older init wrote. Nothing reads it.
const manifestName = "manifest.yaml"

func Shipped() fs.FS {
	starter, err := fs.Sub(tsuneexamples.Files, "factory")
	if err != nil {
		panic(err)
	}
	shipped := fstest.MapFS{}
	add := func(files fs.FS, prefix string, keep func(path string) bool) {
		err := fs.WalkDir(files, ".", func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() || !keep(prefix+path) {
				return err
			}
			body, err := fs.ReadFile(files, path)
			shipped[prefix+path] = &fstest.MapFile{Data: body}
			return err
		})
		if err != nil {
			panic(err)
		}
	}
	add(starter, "", func(string) bool { return true })
	add(tsuneskills.Files, skillsKind.directory+"/", runnerv1.FilePath.MatchString)
	return shipped
}

func readShippedFiles(shipped fs.FS) (map[string][]byte, error) {
	files := map[string][]byte{}
	err := fs.WalkDir(shipped, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || path == manifestName {
			return nil
		}
		body, err := fs.ReadFile(shipped, path)
		if err != nil {
			return fmt.Errorf("read shipped %s: %w", path, err)
		}
		files[path] = body
		return nil
	})
	return files, err
}

func shippedMode(rel string) fs.FileMode {
	if strings.HasPrefix(rel, "scripts/") {
		return 0o700
	}
	return 0o600
}
