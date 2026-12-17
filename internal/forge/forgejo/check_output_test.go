package forgejo

import (
	"net/http"
	"strings"
	"testing"

	"github.com/LeonBerner/jidoka/internal/fakeforgejo"
	"github.com/LeonBerner/jidoka/internal/forge"
)

func failedJob(t *testing.T, log string) (*fakeforgejo.Server, forge.Check) {
	t.Helper()
	server, app := newServer(t)
	pull := server.AddPull(app, "jidoka/j_1", "main")
	// The link names the run by its number and the job by its place.
	check := forge.Check{Name: "ci / test (push)", Link: "/owner/app/actions/runs/3/jobs/1"}
	server.Update(func() {
		pull.HeadSHA = "head"
		app.Statuses["head"] = []fakeforgejo.Status{{Context: check.Name, State: "failure", TargetURL: check.Link, Description: "Failing after 1m"}}
		app.Runs = []fakeforgejo.Run{
			{ID: 3, Number: 1, Jobs: []fakeforgejo.Job{{ID: 5, Log: "another run's\n"}}},
			{ID: 41, Number: 3, Jobs: []fakeforgejo.Job{{ID: 77, Log: "another job's\n"}, {ID: 78, Log: log}}},
		}
	})
	return server, check
}

func TestCheckOutputFindsTheJobByItsPlaceInTheRun(t *testing.T) {
	server, check := failedJob(t, "--- FAIL: TestAdd\n")
	output, err := newForge(server).CheckOutput(t.Context(), repo, 1, check)
	if err != nil || output.Summary != "Failing after 1m" || output.Log != "--- FAIL: TestAdd\n" || output.Truncated {
		t.Fatalf("CheckOutput = %+v, %v", output, err)
	}
}

func TestCheckOutputOfALongLogIsItsEnd(t *testing.T) {
	server, check := failedJob(t, strings.Repeat(strings.Repeat("x", 100)+"\n", 12<<10)+"--- FAIL: TestAdd\n")
	output, err := newForge(server).CheckOutput(t.Context(), repo, 1, check)
	if err != nil || !output.Truncated || len(output.Log) > maxLogBytes || !strings.HasSuffix(output.Log, "\n--- FAIL: TestAdd\n") {
		t.Fatalf("CheckOutput = truncated %t, %d bytes, %v", output.Truncated, len(output.Log), err)
	}
	if first, _, _ := strings.Cut(output.Log, "\n"); len(first) != 100 {
		t.Fatalf("the log starts with a line of %d bytes, cut in two", len(first))
	}
}

func TestCheckOutputWithoutALogIsTheDescription(t *testing.T) {
	server, check := failedJob(t, "--- FAIL: TestAdd\n")
	server.Update(func() { server.NoJobLogs = true })
	output, err := newForge(server).CheckOutput(t.Context(), repo, 1, check)
	if err != nil || output.Summary != "Failing after 1m" || output.Log != "" {
		t.Fatalf("CheckOutput on an older Forgejo = %+v, %v", output, err)
	}
	server.Fail(http.MethodGet, "/repos/owner/app/actions/runs", http.StatusBadGateway, "", 1)
	output, err = newForge(server).CheckOutput(t.Context(), repo, 1, check)
	if !forge.IsTransient(err) || output.Summary != "Failing after 1m" {
		t.Fatalf("CheckOutput while Forgejo fails = %+v, %v", output, err)
	}
}
