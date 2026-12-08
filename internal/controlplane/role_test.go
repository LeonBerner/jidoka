package controlplane

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/api/jidoka/v1/jidokav1connect"
	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/fakegh"
	"github.com/LeonBerner/jidoka/internal/identity"
)

func TestEachRoleParsesFromItsName(t *testing.T) {
	for _, name := range strings.Split(Roles(), "|") {
		role, err := ParseRole(name)
		if err != nil || role.String() != name {
			t.Fatalf("ParseRole(%q) = (%v, %v)", name, role, err)
		}
	}
	if _, err := ParseRole("worker"); err == nil {
		t.Fatal("ParseRole(worker) = nil error")
	}
}

// Each role answers only its own part of the API: the fan-out the streams, the
// scheduler nothing but /healthz.
func TestEachRoleServesItsOwnRoutes(t *testing.T) {
	fakegh.Install(t, testConfig().GitHub.Handle)
	stores := openTestStores(t)
	server, err := New(testConfig(), stores, testFactory(), "v", io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	token, err := stores.Identity.CreateToken(t.Context(), "runner-1", identity.RoleAll)
	if err != nil {
		t.Fatal(err)
	}
	type answers struct{ health, list, watch, mcp bool }
	for role, want := range map[Role]answers{
		RoleAll:       {health: true, list: true, watch: true, mcp: true},
		RoleAPI:       {health: true, list: true, watch: true, mcp: true},
		RoleFanout:    {health: true, watch: true},
		RoleScheduler: {health: true},
	} {
		web := httptest.NewServer(server.handler(role))
		client := jidokav1connect.NewJobServiceClient(web.Client(), web.URL+"/api")
		// A route that is not there is a 404, which Connect reads as unimplemented.
		found := func(err error) bool { return connect.CodeOf(err) != connect.CodeUnimplemented }
		_, listErr := client.ListJobs(t.Context(), withToken(connect.NewRequest(&jidokav1.ListJobsRequest{}), token))
		ctx, cancel := context.WithCancel(t.Context())
		stream, err := client.WatchJobs(ctx, withToken(connect.NewRequest(&jidokav1.WatchJobsRequest{}), token))
		watched := err == nil && stream.Receive()
		if !watched {
			watched = found(stream.Err())
		}
		cancel()
		stream.Close()
		status := func(method, path string) int {
			request, _ := http.NewRequest(method, web.URL+path, strings.NewReader("{}"))
			request.Header.Set("Authorization", "Bearer "+token)
			request.Header.Set("Content-Type", "application/json")
			response, err := web.Client().Do(request)
			if err != nil {
				t.Fatal(err)
			}
			response.Body.Close()
			return response.StatusCode
		}
		got := answers{
			health: status(http.MethodGet, "/healthz") == http.StatusOK,
			list:   found(listErr),
			watch:  watched,
			mcp:    status(http.MethodPost, "/mcp") != http.StatusNotFound,
		}
		web.Close()
		if got != want {
			t.Errorf("%s answers %+v, want %+v", role, got, want)
		}
	}
}

func TestARoleOtherThanAllNeedsPostgres(t *testing.T) {
	fakegh.Install(t, testConfig().GitHub.Handle)
	server, err := New(testConfig(), openTestStores(t), testFactory(), "v", io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if err := server.Serve(t.Context(), RoleAPI, nil); err == nil || !strings.Contains(err.Error(), "needs PostgreSQL") {
		t.Fatalf("Serve(api) on SQLite = %v, want it to need PostgreSQL", err)
	}
}

func TestChangesSurviveTheChannelInPayloadsThatFit(t *testing.T) {
	var sent []change
	for i := range 2000 {
		sent = append(sent, change{job: "job_" + strings.Repeat("x", i%7), run: map[bool]string{true: "run_1"}[i%2 == 0], output: i%3 == 0})
	}
	payloads := encodeChanges("cp_1", sent)
	if len(payloads) < 2 {
		t.Fatalf("%d changes fit in %d payload, want them split", len(sent), len(payloads))
	}
	var heard []change
	for _, payload := range payloads {
		if len(payload) > database.MaxPayload {
			t.Fatalf("a payload is %d bytes, more than %d", len(payload), database.MaxPayload)
		}
		from, changes, ok := decodeChanges(payload)
		if !ok || from != "cp_1" {
			t.Fatalf("decodeChanges = (%q, %v)", from, ok)
		}
		heard = append(heard, changes...)
	}
	if !slices.Equal(heard, sent) {
		t.Fatal("the changes heard differ from those sent")
	}
	for _, bad := range []string{"cp_1", "cp_1\njob\trun", "cp_1\n\trun\t", "cp_1\njob\trun\tlater"} {
		if _, _, ok := decodeChanges(bad); ok {
			t.Errorf("decodeChanges(%q) parsed", bad)
		}
	}
}
