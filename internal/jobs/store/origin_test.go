package jobstore

import (
	"testing"
)

func TestCreateTicketRecordsItsSourceAndLink(t *testing.T) {
	store := openStore(t)
	linear := request("linear:abc")
	linear.Source, linear.Origin, linear.SourceURL = "linear", "linear", "https://linear.app/team/issue/ENG-1/fix"
	created, _, err := store.CreateTicket(t.Context(), linear)
	if err != nil {
		t.Fatal(err)
	}
	if got := reload(t, store, created.ID); got.Origin != "linear" || got.SourceURL != "https://linear.app/team/issue/ENG-1/fix" {
		t.Fatalf("source = %q, link = %q", got.Origin, got.SourceURL)
	}

	// A link that is not http or https is never stored, so the UI cannot be
	// made to run script.
	bad := request("linear:bad")
	bad.Source, bad.Origin, bad.SourceURL = "linear", "linear", "javascript:alert(1)"
	created, _, err = store.CreateTicket(t.Context(), bad)
	if err != nil {
		t.Fatal(err)
	}
	if got := reload(t, store, created.ID); got.SourceURL != "" {
		t.Fatalf("link = %q", got.SourceURL)
	}

	// With no origin given, it is worked out from the intake and the key.
	if got := createTicket(t, store, "api:plain"); got.Origin != OriginAPI {
		t.Fatalf("source = %q", got.Origin)
	}
}

func TestListTicketsFiltersBySource(t *testing.T) {
	store := openStore(t)
	createTicket(t, store, "api:1")
	linear := request("linear:1")
	linear.Source, linear.Origin = "linear", "linear"
	want, _, err := store.CreateTicket(t.Context(), linear)
	if err != nil {
		t.Fatal(err)
	}
	listed, err := store.ListTickets(t.Context(), TicketFilter{Source: "linear"})
	if err != nil || len(listed) != 1 || listed[0].ID != want.ID {
		t.Fatalf("listed = %+v, err = %v", listed, err)
	}
	if listed, _ := store.ListTickets(t.Context(), TicketFilter{Source: "jira"}); len(listed) != 0 {
		t.Fatalf("listed = %+v", listed)
	}
	if listed, _ := store.ListTickets(t.Context(), TicketFilter{}); len(listed) != 2 {
		t.Fatalf("listed = %+v", listed)
	}
}
