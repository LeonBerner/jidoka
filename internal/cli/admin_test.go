package cli

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/database/databasetest"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

// adminConfig writes a config whose database is a new SQLite file, and returns the config's
// path and the database's.
func adminConfig(t *testing.T) (cfgPath, dbPath string) {
	t.Helper()
	dir := t.TempDir()
	cfgPath = filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(cfgPath, []byte("github:\n  handle: jidoka-bot\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return cfgPath, filepath.Join(dir, ".jidoka", "jobs.db")
}

// openJobs opens the jobs store of the database at path, which closes when the test ends.
func openJobs(t *testing.T, path string) (*database.DB, *jobstore.Store) {
	t.Helper()
	db, err := database.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db, jobstore.New(db, runstore.New(db))
}

// runAdmin runs `jidoka admin` with args on the config, and returns what it printed.
func runAdmin(t *testing.T, cfgPath string, stdin io.Reader, args ...string) string {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := Execute(t.Context(), append([]string{"--config", cfgPath, "admin"}, args...), stdin, &stdout, &stderr, "v1")
	if code != 0 {
		t.Fatalf("admin %v code=%d out=%q err=%q", args, code, stdout.String(), stderr.String())
	}
	return stdout.String()
}

func TestAdminRebuildProjectionsRestoresAScrambledJob(t *testing.T) {
	cfgPath, dbPath := adminConfig(t)
	db, store := openJobs(t, dbPath)
	job, _, err := store.CreateJob(t.Context(), jobstore.NewJob{
		Source: "api", Repo: "owner/repo", Title: "Fix it", Body: "Fix it", Agent: "default", CreatedBy: "alice", SourceKey: "cli:rebuild",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := databasetest.SQL(db).ExecContext(t.Context(), `UPDATE jobs SET title='scrambled', state='failed' WHERE id=?`, job.ID); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	rebuild := func() string { return runAdmin(t, cfgPath, strings.NewReader(""), "rebuild-projections") }
	if got, want := rebuild(), "rebuilt 1 jobs from their event logs: 1 changed, 0 skipped\n"; got != want {
		t.Fatalf("first run printed %q, want %q", got, want)
	}
	if got, want := rebuild(), "rebuilt 1 jobs from their event logs: 0 changed, 0 skipped\n"; got != want {
		t.Fatalf("second run printed %q, want %q", got, want)
	}

	_, store = openJobs(t, dbPath)
	restored, err := store.Job(t.Context(), job.ID)
	if err != nil || restored.Title != "Fix it" || restored.State != "working" {
		t.Fatalf("job = %+v, err = %v, want its title and state back", restored, err)
	}
}

func TestAdminExportEventsImportsIntoAnotherDatabaseAsTheSameJob(t *testing.T) {
	sourceConfig, sourcePath := adminConfig(t)
	sourceDB, source := openJobs(t, sourcePath)
	job, _, err := source.CreateJob(t.Context(), jobstore.NewJob{
		Source: "api", Repo: "owner/repo", Title: "Fix it", Body: "Fix it", Agent: "default", CreatedBy: "alice", SourceKey: "cli:export",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := source.Cancel(t.Context(), job.ID, "alice"); err != nil {
		t.Fatal(err)
	}
	want, err := source.Job(t.Context(), job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := sourceDB.Close(); err != nil {
		t.Fatal(err)
	}

	exported := runAdmin(t, sourceConfig, strings.NewReader(""), "export-events", job.ID)
	if lines := strings.Count(exported, "\n"); lines != 2 {
		t.Fatalf("export of a created and cancelled job wrote %d lines, want 2:\n%s", lines, exported)
	}

	targetConfig, targetPath := adminConfig(t)
	if got, want := runAdmin(t, targetConfig, strings.NewReader(exported), "import-events"), "imported 1 jobs: 1 new, 0 unchanged\n"; got != want {
		t.Fatalf("import printed %q, want %q", got, want)
	}
	file := filepath.Join(t.TempDir(), "events.jsonl")
	if err := os.WriteFile(file, []byte(exported), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, want := runAdmin(t, targetConfig, nil, "import-events", file), "imported 1 jobs: 0 new, 1 unchanged\n"; got != want {
		t.Fatalf("a second import printed %q, want %q", got, want)
	}

	_, target := openJobs(t, targetPath)
	if got, err := target.Job(t.Context(), job.ID); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("imported job = %+v, %v, want %+v", got, err, want)
	}
	if again := runAdmin(t, targetConfig, strings.NewReader(""), "export-events", job.ID); again != exported {
		t.Fatalf("the imported job exports as\n%s\nwant\n%s", again, exported)
	}
}
