package controlplane

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runs"
)

func gatedFactory() *factory.Factory {
	return &factory.Factory{
		Pipelines: map[string]factory.Pipeline{
			"default": {
				Name:       "default",
				SendBackTo: map[string]string{"approve-spec": "spec"},
				Steps: []runnerv1.Step{
					{Name: "checkout", Run: "true"},
					{Name: "spec", Run: "true"},
					{Name: "approve-spec", Gate: &runnerv1.Gate{Message: "Build this spec?", Details: "spec.md", TimeoutMillis: int64((24 * time.Hour).Milliseconds())}},
					{Name: "implement", Run: "true"},
					{Name: "publish", Run: "true"},
				},
			},
		},
		Files: map[string]string{},
	}
}

func pauseJobAtGate(t *testing.T, f *fixture, key, details string) jobstore.Job {
	t.Helper()
	created := f.run(t, key)
	if _, err := f.store.QueueRun(t.Context(), created.Id, runnerv1.StepsHarness, nil, 0); err != nil {
		t.Fatal(err)
	}
	runReq, err := f.server.engine.Assign(t.Context(), "runner-1", runnerv1.Hello{Harnesses: []string{runnerv1.StepsHarness}})
	if err != nil || runReq == nil || runReq.JobID != created.Id {
		t.Fatalf("assign = %+v (want job %s), err = %v", runReq, created.Id, err)
	}
	completion := runnerv1.Completion{
		State:       string(runs.Waiting),
		GateStep:    "approve-spec",
		GateDetails: details,
		Checkpoint: &runnerv1.Checkpoint{
			FailedStep:   "approve-spec",
			HeadSHA:      "1111111",
			BaseRef:      "origin/main",
			BaseSHA:      "0000000",
			Patch:        []byte("spec-patch"),
			ControlFiles: map[string]string{"spec.md": details},
		},
		Stages: []runnerv1.StageResult{
			{Name: "checkout", Kind: "step", State: "succeeded"},
			{Name: "spec", Kind: "step", State: "succeeded"},
			{Name: "approve-spec", Kind: "gate", State: runnerv1.StageWaiting},
			{Name: "implement", Kind: "step", State: runnerv1.StageSkipped},
			{Name: "publish", Kind: "step", State: runnerv1.StageSkipped},
		},
	}
	f.mustComplete(t, f.token, runReq.RunID, completion)
	tk, err := f.store.Job(t.Context(), created.Id)
	if err != nil {
		t.Fatal(err)
	}
	if tk.State != jobs.Waiting {
		t.Fatalf("job state = %q, want waiting", tk.State)
	}
	return tk
}

type auditRecord struct {
	Audit     bool   `json:"audit"`
	Action    string `json:"action"`
	ActorID   string `json:"actor_id"`
	ActorName string `json:"actor_name"`
	Target    string `json:"target"`
	Outcome   string `json:"outcome"`
}

func parseAuditRecords(t *testing.T, raw string) []auditRecord {
	t.Helper()
	var out []auditRecord
	for _, line := range strings.Split(strings.TrimSpace(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] != '{' {
			continue
		}
		var rec auditRecord
		if err := json.Unmarshal([]byte(line), &rec); err == nil && rec.Audit {
			out = append(out, rec)
		}
	}
	return out
}

func hasAudit(records []auditRecord, action, target, actorName string) bool {
	for _, rec := range records {
		if rec.Action == action && rec.Target == target && rec.Outcome == "succeeded" && (actorName == "" || rec.ActorName == actorName) {
			return true
		}
	}
	return false
}

func outputEvent(seq int64, stream, text string) json.RawMessage {
	raw, _ := json.Marshal(runnerv1.RunEvent{
		Sequence: seq,
		Time:     "2026-11-25T10:00:00Z",
		Type:     "process.output",
		Stream:   stream,
		Encoding: "base64",
		Data:     base64.StdEncoding.EncodeToString([]byte(text)),
	})
	return raw
}

func stepEvent(seq int64, name string) json.RawMessage {
	raw, _ := json.Marshal(runnerv1.RunEvent{
		Sequence: seq,
		Time:     "2026-11-25T10:00:00Z",
		Type:     "step.started",
		Message:  "name=" + name,
	})
	return raw
}

func (f *fixture) ingest(t *testing.T, runID string, events ...json.RawMessage) {
	t.Helper()
	if ack := f.sendEvents(t, f.token, runID, events...); ack.Error != "" {
		t.Fatalf("ingest: %s", ack.Error)
	}
}
