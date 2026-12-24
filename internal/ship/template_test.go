package ship

import (
	"bytes"
	"io/fs"
	"maps"
	"os"
	"path"
	"sync"
	"testing"
	"testing/fstest"
)

type repoTemplate struct {
	once  sync.Once
	built string
	files fstest.MapFS
}

func (r *repoTemplate) copy(t *testing.T, build func(root string)) string {
	t.Helper()
	r.once.Do(func() {
		root := t.TempDir()
		build(root)
		files := fstest.MapFS{}
		err := fs.WalkDir(os.DirFS(root), ".", func(name string, entry fs.DirEntry, err error) error {
			if err != nil || name == "." {
				return err
			}
			info, err := entry.Info()
			if err != nil {
				return err
			}
			file := &fstest.MapFile{Mode: info.Mode()}
			if !entry.IsDir() {
				file.Data, err = fs.ReadFile(os.DirFS(root), name)
			}
			files[name] = file
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		r.built, r.files = root, files
	})
	if r.files == nil {
		t.Fatal("the test that built the template failed")
	}
	root := t.TempDir()
	files := maps.Clone(r.files)
	for name, file := range files {
		if path.Base(name) == "config" {
			files[name] = &fstest.MapFile{Mode: file.Mode, Data: bytes.ReplaceAll(file.Data, []byte(r.built), []byte(root))}
		}
	}
	if err := os.CopyFS(root, files); err != nil {
		t.Fatal(err)
	}
	return root
}
