package factory

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing/fstest"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	jidokaexamples "github.com/LeonBerner/jidoka/examples"
	"github.com/LeonBerner/jidoka/internal/strictyaml"
	jidokaskills "github.com/LeonBerner/jidoka/skills"
	"go.yaml.in/yaml/v3"
)

const ManifestName = "manifest.yaml"

const manifestHeader = "# Written by jidoka init and jidoka factory upgrade.\n" +
	"# Hashes of shipped factory files as last installed, used to tell edited files from out-of-date ones.\n"

type FileStatus string

const (
	FileCurrent FileStatus = "current"
	// FileCustomized was edited on top of the current shipped version.
	FileCustomized FileStatus = "customized"
	FileOutdated   FileStatus = "outdated"
	// An upgrade of a FileEdited would overwrite local edits.
	FileEdited  FileStatus = "edited"
	FileMissing FileStatus = "missing"
)

type FileUpdate struct {
	Path   string     `json:"path"`
	Status FileStatus `json:"status"`
}

type Manifest struct {
	Files map[string]string `yaml:"files"`
}

type UpgradeAction string

const (
	ActionUpdated UpgradeAction = "updated"
	ActionCreated UpgradeAction = "created"
	ActionSkipped UpgradeAction = "skipped"
)

type UpgradeEntry struct {
	Path   string
	Status FileStatus
	Action UpgradeAction
	Diff   string
}

type UpgradeResult struct {
	Entries         []UpgradeEntry
	ManifestUpdated bool
}

func Shipped() fs.FS {
	starter, err := fs.Sub(jidokaexamples.Files, "factory")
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
	add(jidokaskills.Files, skillsKind.directory+"/", runnerv1.FilePath.MatchString)
	return shipped
}

func HashBytes(body []byte) string {
	sum := sha256.Sum256(body)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func LoadManifest(directory string) (Manifest, bool, error) {
	path := filepath.Join(directory, ManifestName)
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Manifest{Files: map[string]string{}}, false, nil
	}
	if err != nil {
		return Manifest{}, false, fmt.Errorf("inspect %s: %w", ManifestName, err)
	}
	if !info.Mode().IsRegular() {
		return Manifest{}, false, fmt.Errorf("%s already exists and is not a regular file", ManifestName)
	}
	if info.Size() > maxFileBytes {
		return Manifest{}, false, fmt.Errorf("%s exceeds %d bytes", ManifestName, maxFileBytes)
	}
	body, err := os.ReadFile(path)
	if err != nil {
		return Manifest{}, false, fmt.Errorf("read %s: %w", ManifestName, err)
	}
	var manifest Manifest
	if err := strictyaml.Decode(path, body, &manifest); err != nil {
		return Manifest{}, false, err
	}
	if manifest.Files == nil {
		manifest.Files = map[string]string{}
	}
	return manifest, true, nil
}

func WriteManifest(directory string, manifest Manifest) error {
	path := filepath.Join(directory, ManifestName)
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%s already exists and is not a regular file", ManifestName)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("inspect %s: %w", ManifestName, err)
	}
	if manifest.Files == nil {
		manifest.Files = map[string]string{}
	}
	encoded, err := yaml.Marshal(manifest)
	if err != nil {
		return fmt.Errorf("encode %s: %w", ManifestName, err)
	}
	body := append([]byte(manifestHeader), encoded...)
	return writeFileAtomic(path, body, 0o600)
}

func InitManifest(directory string) (bool, error) {
	return InitManifestAgainst(directory, Shipped())
}

func InitManifestAgainst(directory string, shipped fs.FS) (bool, error) {
	manifest, exists, err := LoadManifest(directory)
	if err != nil {
		return false, err
	}
	files, err := readShippedFiles(shipped)
	if err != nil {
		return false, err
	}
	changed := !exists
	for _, rel := range slices.Sorted(maps.Keys(files)) {
		if _, already := manifest.Files[rel]; already {
			continue
		}
		target := filepath.Join(directory, filepath.FromSlash(rel))
		info, err := os.Lstat(target)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return false, fmt.Errorf("inspect %s: %w", rel, err)
		}
		if !info.Mode().IsRegular() {
			return false, fmt.Errorf("%s is not a regular file", rel)
		}
		body, err := os.ReadFile(target)
		if err != nil {
			return false, fmt.Errorf("read %s: %w", rel, err)
		}
		shippedHash := HashBytes(files[rel])
		if HashBytes(body) == shippedHash {
			manifest.Files[rel] = shippedHash
			changed = true
		}
	}
	if !changed {
		return false, nil
	}
	if err := WriteManifest(directory, manifest); err != nil {
		return false, err
	}
	return true, nil
}

func Check(directory string) ([]FileUpdate, error) {
	return CheckAgainst(directory, Shipped())
}

func CheckAgainst(directory string, shipped fs.FS) ([]FileUpdate, error) {
	manifest, _, err := LoadManifest(directory)
	if err != nil {
		return nil, err
	}
	files, err := readShippedFiles(shipped)
	if err != nil {
		return nil, err
	}
	var updates []FileUpdate
	for _, rel := range slices.Sorted(maps.Keys(files)) {
		status, _, err := classifyFile(directory, rel, files[rel], manifest.Files[rel])
		if err != nil {
			return nil, err
		}
		switch status {
		case FileOutdated, FileEdited, FileMissing:
			updates = append(updates, FileUpdate{Path: rel, Status: status})
		}
	}
	slices.SortFunc(updates, func(a, b FileUpdate) int {
		return strings.Compare(a.Path, b.Path)
	})
	return updates, nil
}

func Upgrade(directory string, force bool) (UpgradeResult, error) {
	return UpgradeAgainst(directory, Shipped(), force)
}

func UpgradeAgainst(directory string, shipped fs.FS, force bool) (UpgradeResult, error) {
	info, err := os.Lstat(directory)
	if err != nil {
		return UpgradeResult{}, fmt.Errorf("inspect factory directory %s: %w", directory, err)
	}
	if !info.IsDir() {
		return UpgradeResult{}, fmt.Errorf("factory %s is not a directory", directory)
	}
	manifest, exists, err := LoadManifest(directory)
	if err != nil {
		return UpgradeResult{}, err
	}
	files, err := readShippedFiles(shipped)
	if err != nil {
		return UpgradeResult{}, err
	}

	next := Manifest{Files: make(map[string]string, len(files))}
	activeKeys := make(map[string]bool, len(files))
	dirty := false
	var result UpgradeResult

	for _, rel := range slices.Sorted(maps.Keys(files)) {
		shippedBody := files[rel]
		shippedHash := HashBytes(shippedBody)
		recorded := manifest.Files[rel]
		activeKeys[rel] = true
		status, diskBody, err := classifyFile(directory, rel, shippedBody, recorded)
		if err != nil {
			return UpgradeResult{}, err
		}
		target := filepath.Join(directory, filepath.FromSlash(rel))

		switch status {
		case FileCurrent:
			next.Files[rel] = shippedHash
			if manifest.Files[rel] != shippedHash {
				dirty = true
			}
		case FileCustomized:
			next.Files[rel] = shippedHash
			if manifest.Files[rel] != shippedHash {
				dirty = true
			}
		case FileOutdated:
			if err := writeShippedFile(target, rel, shippedBody); err != nil {
				return UpgradeResult{}, err
			}
			next.Files[rel] = shippedHash
			dirty = true
			result.Entries = append(result.Entries, UpgradeEntry{
				Path:   rel,
				Status: status,
				Action: ActionUpdated,
			})
		case FileMissing:
			if err := writeShippedFile(target, rel, shippedBody); err != nil {
				return UpgradeResult{}, err
			}
			next.Files[rel] = shippedHash
			dirty = true
			result.Entries = append(result.Entries, UpgradeEntry{
				Path:   rel,
				Status: status,
				Action: ActionCreated,
			})
		case FileEdited:
			if force {
				if err := writeShippedFile(target, rel, shippedBody); err != nil {
					return UpgradeResult{}, err
				}
				next.Files[rel] = shippedHash
				dirty = true
				result.Entries = append(result.Entries, UpgradeEntry{
					Path:   rel,
					Status: status,
					Action: ActionUpdated,
				})
			} else {
				if recorded != "" {
					next.Files[rel] = recorded
					if manifest.Files[rel] != recorded {
						dirty = true
					}
				}
				result.Entries = append(result.Entries, UpgradeEntry{
					Path:   rel,
					Status: status,
					Action: ActionSkipped,
					Diff:   UnifiedDiff(rel+" (installed)", rel+" (shipped)", string(diskBody), string(shippedBody)),
				})
			}
		}
	}

	slices.SortFunc(result.Entries, func(a, b UpgradeEntry) int {
		return strings.Compare(a.Path, b.Path)
	})

	for rel := range manifest.Files {
		if !activeKeys[rel] {
			dirty = true
			break
		}
	}

	if (dirty || !exists) && len(next.Files) > 0 {
		if err := WriteManifest(directory, next); err != nil {
			return UpgradeResult{}, err
		}
		result.ManifestUpdated = true
	}
	return result, nil
}

func WarningLine(updates []FileUpdate) string {
	if len(updates) == 0 {
		return ""
	}
	names := make([]string, len(updates))
	for i, update := range updates {
		switch update.Status {
		case FileEdited:
			names[i] = update.Path + " (edited)"
		case FileMissing:
			names[i] = update.Path + " (missing)"
		default:
			names[i] = update.Path
		}
	}
	noun := "factory files are"
	if len(updates) == 1 {
		noun = "factory file is"
	}
	return fmt.Sprintf("%s out of date (%s); run jidoka factory upgrade", noun, strings.Join(names, ", "))
}

func classifyFile(directory, rel string, shippedBody []byte, manifestHash string) (FileStatus, []byte, error) {
	target := filepath.Join(directory, filepath.FromSlash(rel))
	info, err := os.Lstat(target)
	if errors.Is(err, fs.ErrNotExist) {
		return FileMissing, nil, nil
	}
	if err != nil {
		return "", nil, fmt.Errorf("inspect %s: %w", rel, err)
	}
	if !info.Mode().IsRegular() {
		return "", nil, fmt.Errorf("%s is not a regular file", rel)
	}
	diskBody, err := os.ReadFile(target)
	if err != nil {
		return "", nil, fmt.Errorf("read %s: %w", rel, err)
	}
	shippedHash := HashBytes(shippedBody)
	diskHash := HashBytes(diskBody)
	switch {
	case diskHash == shippedHash:
		return FileCurrent, diskBody, nil
	case manifestHash != "" && manifestHash == shippedHash:
		return FileCustomized, diskBody, nil
	case manifestHash != "" && diskHash == manifestHash:
		return FileOutdated, diskBody, nil
	default:
		return FileEdited, diskBody, nil
	}
}

func readShippedFiles(shipped fs.FS) (map[string][]byte, error) {
	files := map[string][]byte{}
	err := fs.WalkDir(shipped, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || path == ManifestName {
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

func writeShippedFile(target, rel string, body []byte) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return fmt.Errorf("create directory for %s: %w", rel, err)
	}
	mode := fs.FileMode(0o600)
	if strings.HasPrefix(rel, "scripts/") {
		mode = 0o700
	}
	return writeFileAtomic(target, body, mode)
}

func writeFileAtomic(path string, body []byte, mode fs.FileMode) error {
	temp, err := os.CreateTemp(filepath.Dir(path), ".jidoka-tmp-*")
	if err != nil {
		return fmt.Errorf("create temp file for %s: %w", path, err)
	}
	tempPath := temp.Name()
	cleanup := func() {
		_ = temp.Close()
		_ = os.Remove(tempPath)
	}
	if _, err := temp.Write(body); err != nil {
		cleanup()
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := temp.Chmod(mode); err != nil {
		cleanup()
		return fmt.Errorf("chmod %s: %w", path, err)
	}
	if err := temp.Close(); err != nil {
		_ = os.Remove(tempPath)
		return fmt.Errorf("close %s: %w", path, err)
	}
	if err := os.Rename(tempPath, path); err != nil {
		_ = os.Remove(tempPath)
		return fmt.Errorf("replace %s: %w", path, err)
	}
	return nil
}
