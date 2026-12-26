package controlplane_test

import (
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"testing"

	"github.com/LeonBerner/tsune/api/tsune/revision"
	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/internal/controlplane/planetest"
	"github.com/LeonBerner/tsune/internal/identity"
)

func TestAnyoneCanAskWhichClientsTheServerAccepts(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	want := revision.Server()
	for name, caller := range map[string]*planetest.Client{
		"no token":            p.Anyone(),
		"a wrong token":       p.WithToken("wrong"),
		"an unknown session":  p.WithSession(&http.Cookie{Name: "tsune_session", Value: "wrong"}),
		"a token that works":  p.Operator,
		"a token for reading": p.HostToken(t, "ci-read", identity.ScopeRead),
	} {
		t.Run(name, func(t *testing.T) {
			answer, err := planetest.Call(t, caller.Server.GetServer, &tsunev1.GetServerRequest{})
			if err != nil {
				t.Fatal(err)
			}
			if got := (revision.Side{Revision: answer.ApiRevision, OldestAccepted: answer.OldestClientRevision}); got != want {
				t.Fatalf("GetServer = %+v, want %+v", got, want)
			}
		})
	}
}

func TestTheServerTellsAStrangerOnlyItsRevisions(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	const path = "/api/tsune.v1.ServerService/GetServer"
	for name, answer := range map[string]planetest.Answer{
		"GET":  p.Anyone().Get(t, path+"?encoding=json&message=%7B%7D"),
		"POST": p.Anyone().Post(t, path, map[string]any{}),
	} {
		var fields map[string]any
		if err := json.Unmarshal([]byte(answer.Body), &fields); answer.Status != http.StatusOK || err != nil {
			t.Errorf("%s = %d: %s, want an answer in JSON", name, answer.Status, answer.Body)
			continue
		}
		if got := slices.Sorted(maps.Keys(fields)); !slices.Equal(got, []string{"apiRevision", "oldestClientRevision"}) {
			t.Errorf("%s answers with %v, want only the two revisions", name, got)
		}
		if got := answer.Header.Get("Cache-Control"); got != "no-store" {
			t.Errorf("%s has Cache-Control %q, want no-store, so that a client sees an upgrade at once", name, got)
		}
	}
}
