package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/LeonBerner/tsune/internal/database"
	"github.com/LeonBerner/tsune/internal/jobs/record"
	jobstore "github.com/LeonBerner/tsune/internal/jobs/store"
)

func adminConfig(t *testing.T) (cfgPath, dbPath string) {
	t.Helper()
	dir := t.TempDir()
	cfgPath = filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(cfgPath, []byte("github:\n  handle: tsune-bot\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	writeConfigFile(t, dir, "state/.gitignore", "*\n")
	return cfgPath, filepath.Join(dir, "state", "jobs.db")
}

func openJobs(t *testing.T, path string) (*database.DB, *jobstore.Store) {
	t.Helper()
	db, err := database.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db, jobstore.New(db)
}

func runAdmin(t *testing.T, cfgPath string, args ...string) string {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := Execute(t.Context(), append([]string{"--config", cfgPath, "admin"}, args...), strings.NewReader(""), &stdout, &stderr, "v1")
	if code != 0 {
		t.Fatalf("admin %v code=%d out=%q err=%q", args, code, stdout.String(), stderr.String())
	}
	return stdout.String()
}

func TestAdminExportEventsWritesEachEventAsOneLine(t *testing.T) {
	cfgPath, dbPath := adminConfig(t)
	db, store := openJobs(t, dbPath)
	var ids []string
	for _, key := range []string{"cli:first", "cli:second"} {
		job, _, err := store.CreateJob(t.Context(), record.NewJob{
			Source: "api", Repo: "owner/repo", Title: "Fix it", Body: "Fix it", Agent: "default", CreatedBy: "alice", SourceKey: key,
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.Cancel(t.Context(), job.ID, "bob"); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, job.ID)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	var got []string
	decoder := json.NewDecoder(strings.NewReader(runAdmin(t, cfgPath, append([]string{"export-events"}, ids...)...)))
	for decoder.More() {
		var event struct {
			JobID string `json:"job_id"`
			Seq   int    `json:"seq"`
			Type  string `json:"type"`
			Actor string `json:"actor"`
		}
		if err := decoder.Decode(&event); err != nil {
			t.Fatal(err)
		}
		got = append(got, fmt.Sprintf("%s %d %s %s", event.JobID, event.Seq, event.Type, event.Actor))
	}
	want := []string{
		ids[0] + " 1 job.created alice", ids[0] + " 2 job.cancelled bob",
		ids[1] + " 1 job.created alice", ids[1] + " 2 job.cancelled bob",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("export-events wrote %q, want %q", got, want)
	}
}
