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

// Folder is the factory folder. NamedBy is the setting or the flag with which a
// person named it, and is empty for the default folder, which can be missing.
type Folder struct {
	Path    string
	NamedBy string
}

// FolderFiles is what the factory folder changes, with sorted paths.
type FolderFiles struct {
	Path     string
	Exists   bool
	Replaces []string
	Adds     []string
}

// Layers are the files in effect, also when they do not parse.
type Layers struct {
	Sources map[string]string
	Origins map[string]Origin
	Folder  FolderFiles
}

// ReadLayers returns the files that it could read together with an error. A file
// that it could not read is then in neither map, and never the built-in one.
func ReadLayers(builtIn fs.FS, folder Folder) (Layers, error) {
	shipped, err := readShippedFiles(builtIn)
	if err != nil {
		return Layers{}, err
	}
	files, err := readFolder(folder)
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
	maps.Copy(layers.Sources, files)
	for path := range files {
		layers.Origins[path] = OriginFolder
	}
	return layers, nil
}

func readFolder(folder Folder) (map[string]string, error) {
	directory := folder.Path
	sources := map[string]string{}
	if _, err := os.Lstat(directory); errors.Is(err, fs.ErrNotExist) {
		if folder.NamedBy != "" {
			return nil, fmt.Errorf("%s: the factory folder %s does not exist", folder.NamedBy, directory)
		}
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
