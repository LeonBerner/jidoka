package factory

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
)

type Origin string

const (
	OriginProgram Origin = "program"
	OriginFolder  Origin = "folder"
)

// Layers are the files in effect, also when they do not parse.
type Layers struct {
	Sources map[string]string
	Origins map[string]Origin
}

// ReadLayers takes a folder that does not exist as an empty one. A caller whose
// folder a person named checks it with NamedFolder first.
func ReadLayers(builtIn fs.FS, directory string) (Layers, error) {
	shipped, err := readShippedFiles(builtIn)
	if err != nil {
		return Layers{}, err
	}
	folder, err := readFolder(directory)
	if err != nil {
		return Layers{}, err
	}
	layers := Layers{Sources: map[string]string{}, Origins: map[string]Origin{}}
	for path, body := range shipped {
		if _, found := kindOf(path); found {
			layers.Sources[path] = string(body)
			layers.Origins[path] = OriginProgram
		}
	}
	maps.Copy(layers.Sources, folder)
	for path := range folder {
		layers.Origins[path] = OriginFolder
	}
	return layers, nil
}

// NamedFolder refuses a missing folder, because the built-in files would then
// replace the merge policy of a person who misspelled its name.
func NamedFolder(directory string) (string, error) {
	if _, err := os.Lstat(directory); errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("the factory folder %s does not exist", directory)
	}
	return directory, nil
}

func readFolder(directory string) (map[string]string, error) {
	sources := map[string]string{}
	if _, err := os.Lstat(directory); errors.Is(err, fs.ErrNotExist) {
		return sources, nil
	}
	if _, err := os.ReadDir(directory); err != nil {
		return nil, fmt.Errorf("read the factory folder: %w", err)
	}
	total := 0
	for _, kind := range sourceKinds {
		paths, err := kind.find(directory)
		if err != nil {
			return nil, kind.problem(cmp.Or(kind.file, kind.directory), err)
		}
		for _, relative := range paths {
			if err := checkName(kind, relative); err != nil {
				return nil, err
			}
			body, err := readFile(filepath.Join(directory, filepath.FromSlash(relative)))
			if err != nil {
				return nil, kind.problem(relative, err)
			}
			if kind.carried {
				if total += len(body); total > maxFactoryFiles {
					return nil, errFilesTooBig
				}
			}
			sources[relative] = body
		}
	}
	return sources, nil
}

// find never hides a read error, because the built-in files would then replace
// the ones that it could not read.
func (k sourceKind) find(directory string) ([]string, error) {
	root := filepath.Join(directory, cmp.Or(k.file, k.directory))
	info, err := os.Lstat(root)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, nil
	case err != nil:
		return nil, err
	case k.file != "":
		return []string{k.file}, nil
	}
	var paths []string
	if !k.nested {
		entries, err := os.ReadDir(root)
		for _, entry := range entries {
			if k.holds(entry.Name()) {
				paths = append(paths, k.directory+"/"+entry.Name())
			}
		}
		return paths, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s must be a folder, and not a link or a file", root)
	}
	err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		if entry.Type()&fs.ModeSymlink != 0 {
			return fmt.Errorf("%s must be a regular file or a folder, and not a link", path)
		}
		// The walk only visits paths under root, so Rel cannot fail.
		file, _ := filepath.Rel(root, path)
		if file = filepath.ToSlash(file); k.holds(file) {
			paths = append(paths, k.directory+"/"+file)
		}
		return nil
	})
	return paths, err
}
