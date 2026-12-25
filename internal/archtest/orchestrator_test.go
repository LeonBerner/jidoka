package archtest

import (
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	jobStore      = module + "internal/jobs/store"
	enginePackage = module + "internal/engine"
)

var commands = []string{
	"CreateJob", "ApproveGate", "DenyGate", "SendBackGate", "RunAgain", "Rerun", "RerunFromStep", "AllowHeldPush",
	"Reply", "RecordMerge", "RecordMergeSent", "Cancel",
}

const orchestratorFile = "internal/engine/orchestrator.go"

// The engine has a port with the methods of the jobs store, and either one can start a job.
var stores = []string{enginePackage, jobStore}

func TestOnlyTheOrchestratorStartsSignalsAndCancelsJobs(t *testing.T) {
	packages := listWithExports(t)
	checked := 0
	for _, listed := range packages {
		if listed.DepOnly || slices.Contains(stores, listed.ImportPath) || !slices.ContainsFunc(listed.Imports, isStore) {
			continue
		}
		checked++
		for _, call := range storeCalls(t, packages, listed) {
			if slices.Contains(commands, call.method) {
				t.Errorf("%s:%d calls Store.%s; start, signal and cancel jobs through orchestrator.Orchestrator", call.file, call.line, call.method)
			}
		}
	}
	if checked < 3 {
		t.Fatalf("checked %d packages that import the jobs store, which means the listing is wrong", checked)
	}
}

func TestEveryStoreCallOfTheOrchestratorIsACommand(t *testing.T) {
	packages := listWithExports(t)
	engine := slices.IndexFunc(packages, func(listed listedPackage) bool { return listed.ImportPath == enginePackage })
	if engine < 0 {
		t.Fatal("go list does not name internal/engine")
	}
	checked := 0
	for _, call := range storeCalls(t, packages, packages[engine]) {
		if call.file != orchestratorFile {
			continue
		}
		checked++
		if !slices.Contains(commands, call.method) {
			t.Errorf("%s:%d calls Store.%s, which commands does not list, so any module can call it", call.file, call.line, call.method)
		}
	}
	if checked == 0 {
		t.Fatalf("%s calls no method of the jobs store; name the file that does", orchestratorFile)
	}
}

type listedPackage struct {
	ImportPath string
	Dir        string
	GoFiles    []string
	Imports    []string
	Export     string
	DepOnly    bool
}

func listWithExports(t *testing.T) []listedPackage {
	t.Helper()
	command := exec.Command("go", "list", "-export", "-deps", "-json=ImportPath,Dir,GoFiles,Imports,Export,DepOnly", module+"...")
	command.Dir = "../.."
	output, err := command.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			t.Fatalf("go list: %v\n%s", err, exitErr.Stderr)
		}
		t.Fatalf("go list: %v", err)
	}
	var packages []listedPackage
	decoder := json.NewDecoder(strings.NewReader(string(output)))
	for {
		var listed listedPackage
		if err := decoder.Decode(&listed); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			t.Fatalf("read go list output: %v", err)
		}
		packages = append(packages, listed)
	}
	return packages
}

type storeCall struct {
	file   string
	line   int
	method string
}

func storeCalls(t *testing.T, packages []listedPackage, listed listedPackage) []storeCall {
	t.Helper()
	exports := map[string]string{}
	for _, dependency := range packages {
		exports[dependency.ImportPath] = dependency.Export
	}
	fileSet := token.NewFileSet()
	imports := importer.ForCompiler(fileSet, "gc", func(path string) (io.ReadCloser, error) {
		if exports[path] == "" {
			return nil, fmt.Errorf("no export data for %s", path)
		}
		return os.Open(exports[path])
	})
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	var files []*ast.File
	for _, name := range listed.GoFiles {
		file, err := parser.ParseFile(fileSet, filepath.Join(listed.Dir, name), nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, file)
	}
	info := &types.Info{Selections: map[*ast.SelectorExpr]*types.Selection{}}
	config := types.Config{Importer: imports}
	if _, err := config.Check(listed.ImportPath, fileSet, files, info); err != nil {
		t.Fatalf("type-check %s: %v", listed.ImportPath, err)
	}
	var calls []storeCall
	for selector, selection := range info.Selections {
		method, ok := selection.Obj().(*types.Func)
		if !ok || method.Pkg() == nil || !isStore(method.Pkg().Path()) {
			continue
		}
		if named, ok := types.Unalias(derefed(method.Signature().Recv().Type())).(*types.Named); ok && named.Obj().Name() == "Store" {
			position := fileSet.Position(selector.Pos())
			name, err := filepath.Rel(root, position.Filename)
			if err != nil {
				t.Fatal(err)
			}
			calls = append(calls, storeCall{file: filepath.ToSlash(name), line: position.Line, method: method.Name()})
		}
	}
	return calls
}

func isStore(path string) bool { return slices.Contains(stores, path) }

func derefed(recv types.Type) types.Type {
	if pointer, ok := recv.(*types.Pointer); ok {
		return pointer.Elem()
	}
	return recv
}
