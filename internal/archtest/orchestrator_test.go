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

const jobStore = module + "internal/jobs/store"

// commands are the jobs store's methods that start, signal or cancel a job. Only
// the orchestrator's adapter calls them; every other module calls the
// Orchestrator port (internal/orchestrator).
var commands = []string{"CreateJob", "ApproveGate", "DenyGate", "Rerun", "RerunFromStep", "Reply", "RecordMerge", "Cancel"}

// adapter holds the Orchestrators, the built-in one and the durable one. The
// jobs store may call its own methods.
var adapter = []string{module + "internal/engine", jobStore}

func TestOnlyTheOrchestratorStartsSignalsAndCancelsJobs(t *testing.T) {
	packages := listWithExports(t)
	exports := map[string]string{}
	for _, listed := range packages {
		exports[listed.ImportPath] = listed.Export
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
	checked := 0
	for _, listed := range packages {
		if listed.DepOnly || slices.Contains(adapter, listed.ImportPath) || !slices.Contains(listed.Imports, jobStore) {
			continue
		}
		checked++
		for _, call := range storeCommands(t, fileSet, imports, listed) {
			name, _ := filepath.Rel(root, call.position.Filename)
			t.Errorf("%s:%d calls jobstore.Store.%s; start, signal and cancel jobs through orchestrator.Orchestrator", name, call.position.Line, call.method)
		}
	}
	if checked < 3 {
		t.Fatalf("checked %d packages that import the jobs store, which means the listing is wrong", checked)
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

// listWithExports lists every package in the module and its dependencies, with
// the compiler's export data, so the type checker reads imports without source.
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
	position token.Position
	method   string
}

// storeCommands type-checks a package's non-test files and returns each call of
// a command on *jobstore.Store.
func storeCommands(t *testing.T, fileSet *token.FileSet, imports types.Importer, listed listedPackage) []storeCall {
	t.Helper()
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
		method := selection.Obj()
		if selection.Kind() != types.MethodVal || method.Pkg() == nil || method.Pkg().Path() != jobStore || !slices.Contains(commands, method.Name()) {
			continue
		}
		if named, ok := types.Unalias(derefed(selection.Recv())).(*types.Named); ok && named.Obj().Name() == "Store" {
			calls = append(calls, storeCall{position: fileSet.Position(selector.Pos()), method: method.Name()})
		}
	}
	return calls
}

func derefed(recv types.Type) types.Type {
	if pointer, ok := recv.(*types.Pointer); ok {
		return pointer.Elem()
	}
	return recv
}
