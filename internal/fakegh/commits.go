package fakegh

// CommitPR is a pull request that GitHub associates with a commit.
type CommitPR struct {
	Repo   string
	Number int
	Merged bool
}

// SetCommitPRs makes GitHub know a commit, with the pull requests that hold it.
// GitHub answers null for each other commit.
func (g *GitHub) SetCommitPRs(sha string, prs ...CommitPR) {
	g.t.Helper()
	nodes := []map[string]any{}
	for _, pr := range prs {
		nodes = append(nodes, map[string]any{"number": pr.Number, "merged": pr.Merged, "repository": map[string]any{"nameWithOwner": pr.Repo}})
	}
	g.write("commit-prs-"+sha, map[string]any{"associatedPullRequests": map[string]any{"nodes": nodes}})
}
