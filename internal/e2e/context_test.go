package e2e

import (
	"io/fs"
	"net/http"
	"testing"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/api/jidoka/v1/jidokav1connect"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/jobs"
)

// A run records an estimate of what Jidoka put into each agent's context, and
// Insights adds up the runs: the job's steps and the stats give one number.
// The implement agent's context holds the shipped router skill at least.
func TestARunsContextTokensReachInsights(t *testing.T) {
	s := start(t)
	created := s.createPromptJob(t, "linear:ENG-1", "default", "Add a thing")
	s.waitForState(t, created.Id, jobs.Done)

	router, err := fs.ReadFile(factory.Shipped(), "skills/core/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	page, err := s.jobClient().GetJob(t.Context(), withToken(connect.NewRequest(&jidokav1.GetJobRequest{JobId: created.Id}), s.token))
	if err != nil {
		t.Fatal(err)
	}
	var total, implement int64
	runs := 0
	for _, run := range page.Msg.Runs {
		var measured int64
		for _, step := range run.Steps {
			measured += step.ContextTokens
			if step.Name == "implement" {
				implement = step.ContextTokens
			}
		}
		if measured > 0 {
			total += measured
			runs++
		}
	}
	if implement <= int64(len(router))/4 || runs != 2 {
		t.Fatalf("implement context tokens = %d with a %d byte router, runs that measured one = %d; want the implement run and its merge gate run", implement, len(router), runs)
	}

	client := jidokav1connect.NewInsightsServiceClient(http.DefaultClient, "http://"+s.address+"/api")
	stats, err := client.GetStats(t.Context(), withToken(connect.NewRequest(&jidokav1.GetStatsRequest{Days: 7}), s.token))
	if err != nil {
		t.Fatal(err)
	}
	if context := stats.Msg.GetContext(); context.GetTokens() != total || context.GetRuns() != int32(runs) {
		t.Fatalf("stats context = %v, want %d tokens over %d runs", context, total, runs)
	}
	today := stats.Msg.Daily[len(stats.Msg.Daily)-1]
	if today.GetContext().GetTokens() != total {
		t.Fatalf("today's context = %v, want %d tokens", today.GetContext(), total)
	}
}
