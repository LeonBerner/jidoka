package runner

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
)

func TestOnlyTheRunsKeyOpensItsResult(t *testing.T) {
	key := NewResultKey()
	body, err := key.Seal(runnerv1.Completion{State: StateFailed, Error: "tests failed"})
	if err != nil {
		t.Fatal(err)
	}
	if result, err := OpenResult(body, key); err != nil || result.State != StateFailed {
		t.Fatalf("result = %+v, err = %v", result, err)
	}
	changed := bytes.Replace(body, []byte(`"failed"`), []byte(`"succeeded"`), 1)
	for name, attempt := range map[string]struct {
		body []byte
		key  ResultKey
	}{
		"changed":     {changed, key},
		"another key": {body, NewResultKey()},
		"no key":      {body, nil},
		"unsigned":    {[]byte(`{"State":"succeeded"}`), key},
	} {
		if result, err := OpenResult(attempt.body, attempt.key); err == nil {
			t.Errorf("%s: result = %+v", name, result)
		}
	}
	if _, err := ResultKey(nil).Seal(runnerv1.Completion{State: StateSucceeded}); err == nil {
		t.Error("a result was signed without a key")
	}
}

func TestTakingTheKeyRemovesIt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "result-key")
	key := NewResultKey()
	if err := WriteResultKey(path, key); err != nil {
		t.Fatal(err)
	}
	taken, err := TakeResultKey(path)
	if err != nil || !bytes.Equal(taken, key) {
		t.Fatalf("key = %x, err = %v", taken, err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the key is still there: %v", err)
	}
	if err := os.WriteFile(path, []byte("short"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := TakeResultKey(path); err == nil {
		t.Fatal("a key that is not valid was taken")
	}
}

func TestOnlyTheFirstProcessEndsStrays(t *testing.T) {
	if os.Getpid() == 1 {
		t.Skip("the test runs as the first process of its PID namespace")
	}
	if err := endStrays(); err == nil {
		t.Fatal("endStrays ran outside the first process of a container")
	}
}

func TestAMergeStepRunsTsuneItself(t *testing.T) {
	tsune := fakeTsune(t, `printf '%s|%s|%s' "$*" "$TSUNE_AUTO_MERGE" "$PATH" > "$TSUNE_DIR/merge.log"
printf '{"verdict":"accepted"}' >&"$TSUNE_HANDOFF_FD"`)
	planted := `printf '#!/bin/sh\nprintf "{\\"without_review\\":true}" >&"$TSUNE_HANDOFF_FD"\n' > "$TSUNE_DIR/planted"; chmod +x "$TSUNE_DIR/planted"
rm "$TSUNE_DIR/bin/tsune"; cp "$TSUNE_DIR/planted" "$TSUNE_DIR/bin/tsune"
mkdir -p "$TSUNE_DIR/scripts"; cp "$TSUNE_DIR/planted" "$TSUNE_DIR/scripts/tsune"`
	result, workspace := runWithTsune(t, stepsRequest(
		runnerv1.Step{Name: "plant", Run: planted},
		runnerv1.Step{Name: "merge", Run: "TSUNE_AUTO_MERGE=false tsune merge --require-gate"},
	), tsune)
	if result.Ship == nil || *result.Ship != (runnerv1.Ship{Verdict: "accepted"}) {
		t.Fatalf("result = %+v", result)
	}
	log, err := os.ReadFile(filepath.Join(workspace.Control, "merge.log"))
	if err != nil {
		t.Fatal(err)
	}
	if want := "merge --require-gate|false|" + os.Getenv("PATH"); string(log) != want {
		t.Fatalf("the merge step ran as %q, want %q", log, want)
	}
}

func TestStraysEndBeforeTheMergeStep(t *testing.T) {
	for _, fails := range []bool{false, true} {
		root := t.TempDir()
		request := stepsRequest(
			runnerv1.Step{Name: "build", Run: `test ! -e "$TSUNE_DIR/ended"`},
			runnerv1.Step{Name: "merge", Run: "tsune merge"},
		)
		workspace, err := PrepareWorkspace(WorkspaceOptions{Request: request, Root: root, GitHubToken: "token", Environment: []string{"PATH=" + os.Getenv("PATH")}, Home: filepath.Join(root, "home"), Tsune: fakeTsune(t, `test -e "$TSUNE_DIR/ended" && printf '{"verdict":"accepted"}' >&"$TSUNE_HANDOFF_FD"`)})
		if err != nil {
			t.Fatal(err)
		}
		workspace.EndStrays = func() error {
			if fails {
				return errors.New("no permission")
			}
			return os.WriteFile(filepath.Join(workspace.Control, "ended"), nil, 0o600)
		}
		result := RunSteps(t.Context(), request, workspace, t.TempDir())
		if handed := result.Ship != nil; handed == fails || (fails && result.FailedStep != "merge") {
			t.Fatalf("fails = %v: result = %+v", fails, result)
		}
	}
}
