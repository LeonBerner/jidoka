package forge

import (
	"context"
	"errors"
	"testing"
)

type mergeForge struct {
	Forge
	mergeErr error
	pull     PullRequest
	readErr  error
	reads    int
}

func (f *mergeForge) Merge(context.Context, RepoRef, int, string) (MergeResult, error) {
	return MergeResult{}, f.mergeErr
}

func (f *mergeForge) PullRequest(context.Context, RepoRef, int) (PullRequest, error) {
	f.reads++
	return f.pull, f.readErr
}

func TestMergeReadsThePullRequestBackOnlyAfterAnErrorThatCanPass(t *testing.T) {
	lost := Classify(Transient, errors.New("HTTP 502"))
	refused := Classify(Permanent, errors.New("a review is required"))
	merged := PullRequest{State: PRMerged, HeadSHA: "sha1", MergeSHA: "merge1"}
	for _, tc := range []struct {
		name      string
		forge     mergeForge
		want      MergeResult
		wantErr   error
		wantReads int
	}{
		{"merged at the head", mergeForge{mergeErr: lost, pull: merged}, MergeResult{MergeSHA: "merge1"}, nil, 1},
		{"in the merge queue at the head", mergeForge{mergeErr: lost, pull: PullRequest{State: PROpen, HeadSHA: "sha1", Queued: true}}, MergeResult{Queued: true}, nil, 1},
		{"merged at another head", mergeForge{mergeErr: lost, pull: PullRequest{State: PRMerged, HeadSHA: "sha2", MergeSHA: "merge2"}}, MergeResult{}, lost, 1},
		{"in the merge queue at another head", mergeForge{mergeErr: lost, pull: PullRequest{State: PROpen, HeadSHA: "sha2", Queued: true}}, MergeResult{}, lost, 1},
		{"still open", mergeForge{mergeErr: lost, pull: PullRequest{State: PROpen, HeadSHA: "sha1"}}, MergeResult{}, lost, 1},
		{"the read fails too", mergeForge{mergeErr: lost, readErr: errors.New("down")}, MergeResult{}, lost, 1},
		{"refused", mergeForge{mergeErr: refused, pull: merged}, MergeResult{}, refused, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := PullOn(&tc.forge, RepoRef{}, 7).Merge(t.Context(), "sha1")
			if got != tc.want || !errors.Is(err, tc.wantErr) || (tc.wantErr == nil && err != nil) || tc.forge.reads != tc.wantReads {
				t.Fatalf("Merge = %+v, %v after %d reads; want %+v, %v after %d", got, err, tc.forge.reads, tc.want, tc.wantErr, tc.wantReads)
			}
		})
	}
}
