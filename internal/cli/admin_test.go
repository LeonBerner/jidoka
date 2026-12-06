package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/database/databasetest"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

func TestAdminRebuildProjectionsRestoresAScrambledJob(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(cfgPath, []byte("github:\n  handle: jidoka-bot\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	db, err := database.Open(filepath.Join(dir, ".jidoka", "jobs.db"))
	if err != nil {
		t.Fatal(err)
	}
	store := jobstore.New(db, runstore.New(db))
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

	run := func() string {
		var stdout, stderr bytes.Buffer
		code := Execute(t.Context(), []string{"--config", cfgPath, "admin", "rebuild-projections"}, strings.NewReader(""), &stdout, &stderr, "v1")
		if code != 0 {
			t.Fatalf("admin rebuild-projections code=%d out=%q err=%q", code, stdout.String(), stderr.String())
		}
		return stdout.String()
	}
	if got, want := run(), "rebuilt 1 jobs from their event logs: 1 changed, 0 skipped\n"; got != want {
		t.Fatalf("first run printed %q, want %q", got, want)
	}
	if got, want := run(), "rebuilt 1 jobs from their event logs: 0 changed, 0 skipped\n"; got != want {
		t.Fatalf("second run printed %q, want %q", got, want)
	}

	db, err = database.Open(filepath.Join(dir, ".jidoka", "jobs.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	restored, err := jobstore.New(db, runstore.New(db)).Job(t.Context(), job.ID)
	if err != nil || restored.Title != "Fix it" || restored.State != "working" {
		t.Fatalf("job = %+v, err = %v, want its title and state back", restored, err)
	}
}
