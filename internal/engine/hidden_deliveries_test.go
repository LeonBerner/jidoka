package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/LeonBerner/jidoka/internal/engine"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

func TestHideTriggerErrors(t *testing.T) {
	const hidden = "Jidoka could not start a linked job in a repository that it cannot show you"
	deliveries := []jobstore.Delivery{
		{ID: 1, Kind: jobstore.DeliverTrigger, LastError: "open failed", Payload: json.RawMessage(`{"repo":"acme/open"}`)},
		{ID: 2, Kind: jobstore.DeliverTrigger, LastError: "secret failed", Payload: json.RawMessage(`{"repo":"acme/secret"}`)},
		{ID: 3, Kind: jobstore.DeliverTrigger, LastError: "secret failed again", Payload: json.RawMessage(`{"repo":"acme/secret"}`)},
		{ID: 4, Kind: jobstore.DeliverTrigger, LastError: "damaged", Payload: json.RawMessage(`{"repo":7}`)},
		{ID: 5, Kind: jobstore.DeliverTrigger, Payload: json.RawMessage(`{"repo":"acme/waits"}`)},
		{ID: 6, Kind: jobstore.DeliverMessage, LastError: "refused", Payload: json.RawMessage(`{}`)},
	}
	for _, c := range []struct {
		name string
		may  jobs.Repos
		want []string
	}{
		{"a person who may read one repository", jobs.OnlyRepos("acme/open"), []string{"open failed", hidden, hidden, hidden, "", "refused"}},
		{"an admin", jobs.EveryRepo(), []string{"open failed", "secret failed", "secret failed again", hidden, "", "refused"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			var asked [][]string
			shown, err := engine.HideTriggerErrors(context.Background(), deliveries, func(_ context.Context, repos []string) (jobs.Repos, error) {
				asked = append(asked, repos)
				return c.may, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, delivery := range shown {
				got = append(got, delivery.LastError)
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("errors = %q, want %q", got, c.want)
			}
			if len(asked) != 1 || !slices.Equal(asked[0], []string{"acme/open", "acme/secret"}) {
				t.Errorf("asked about %q, want one question about each repository", asked)
			}
			if deliveries[1].LastError != "secret failed" {
				t.Error("the deliveries that came in changed")
			}
		})
	}
	if _, err := engine.HideTriggerErrors(context.Background(), deliveries, func(context.Context, []string) (jobs.Repos, error) {
		return jobs.Repos{}, errors.New("no forge")
	}); err == nil {
		t.Error("a failed question gave no error")
	}
}
