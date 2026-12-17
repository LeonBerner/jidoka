package sources

import (
	"testing"
)

// Opening a pull request moves the issue to the team's In Review state, with the comment.
func TestAPullRequestMovesItsLinearIssueToInReview(t *testing.T) {
	p := newPolling(t)
	job := p.started(t)
	if _, _, err := p.store.Apply(t.Context(), job.ID, prOpened(7)); err != nil {
		t.Fatal(err)
	}
	p.poll(t)
	if got := p.linear.stateOf("a1"); got != "s-review" {
		t.Fatalf("state = %q, want In Review", got)
	}
	if got := p.linear.news("a1"); len(got) != 1 || got[0] != "Jidoka opened a pull request: https://github.com/owner/repo/pull/7" {
		t.Fatalf("comments = %v", got)
	}
}

// A team with no state named In Review keeps its issue where it is, and still hears of the pull request.
func TestAPullRequestLeavesTheStateOfATeamWithNoInReview(t *testing.T) {
	p := newPolling(t)
	p.linear.noReview = true
	job := p.started(t)
	if _, _, err := p.store.Apply(t.Context(), job.ID, prOpened(7)); err != nil {
		t.Fatal(err)
	}
	p.poll(t)
	if got := p.linear.stateOf("a1"); got != "s-progress" {
		t.Fatalf("state = %q, want In Progress kept", got)
	}
	if got := p.linear.news("a1"); len(got) != 1 {
		t.Fatalf("comments = %v", got)
	}
}

// A rerun's start never pulls an issue back from a later started state, such as In Review.
func TestARerunLeavesAnIssueInReviewWhereItIs(t *testing.T) {
	p := newPolling(t)
	job := p.started(t)
	if _, _, err := p.store.Apply(t.Context(), job.ID, prOpened(7)); err != nil {
		t.Fatal(err)
	}
	p.poll(t)
	moves := p.linear.moves
	if _, err := p.store.Rerun(t.Context(), job.ID, "octo", ""); err != nil {
		t.Fatal(err)
	}
	p.poll(t)
	p.poll(t)
	if got := p.linear.stateOf("a1"); got != "s-review" || p.linear.moves != moves {
		t.Fatalf("state = %q, moves = %d then %d: want In Review kept", got, moves, p.linear.moves)
	}
}
