package controlplane_test

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/controlplane"
	"github.com/LeonBerner/jidoka/internal/controlplane/planetest"
)

func TestEachRoleServesItsOwnRoutes(t *testing.T) {
	all := planetest.Start(t, planetest.Options{})
	type answers struct{ health, list, watch, mcp bool }
	for role, want := range map[controlplane.Role]answers{
		controlplane.RoleAll:       {health: true, list: true, watch: true, mcp: true},
		controlplane.RoleAPI:       {health: true, list: true, watch: true, mcp: true},
		controlplane.RoleFanout:    {health: true, watch: true},
		controlplane.RoleScheduler: {health: true},
	} {
		p := all.As(t, role)
		_, listErr := planetest.Call(t, p.Operator.Jobs.ListJobs, &jidokav1.ListJobsRequest{})
		stream, err := p.Operator.Jobs.WatchJobs(t.Context(), connect.NewRequest(&jidokav1.WatchJobsRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		watched := stream.Receive()
		if !watched && planetest.CodeOf(stream.Err()) != connect.CodeUnimplemented {
			t.Errorf("%s ends a watch with %v", role, stream.Err())
		}
		_ = stream.Close()
		got := answers{
			health: p.Anyone().Get(t, "/healthz").Status == http.StatusOK,
			list:   planetest.CodeOf(listErr) != connect.CodeUnimplemented,
			watch:  watched,
			mcp:    p.Operator.Post(t, "/mcp", map[string]any{}).Status != http.StatusNotFound,
		}
		if got != want {
			t.Errorf("%s answers %+v, want %+v", role, got, want)
		}
	}
}

func TestARoleOtherThanAllNeedsPostgres(t *testing.T) {
	loaded := planetest.Steps(runnerv1.Step{Name: "work", Run: "true"})
	server, err := controlplane.New(planetest.Config(), planetest.OpenStores(t), loaded, planetest.Version, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if err := server.Serve(t.Context(), controlplane.RoleAPI, nil); err == nil || !strings.Contains(err.Error(), "needs PostgreSQL") {
		t.Fatalf("Serve(api) on SQLite = %v, want it to need PostgreSQL", err)
	}
}
