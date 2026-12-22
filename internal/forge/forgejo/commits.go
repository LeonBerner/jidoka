package forgejo

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	"github.com/LeonBerner/jidoka/internal/forge"
)

// maxRebased is how many commits of one rebase MergedPRs can go through.
const maxRebased = 50

// MergedPRs asks Forgejo for the pull request of each commit. Forgejo knows only
// the one commit that it records for a merge: the merge commit, the squash
// commit or the last commit of a rebase. For any other commit, MergedPRs
// searches the newest commits of the default branch for the merge that brought
// the commit in.
func (f *Forge) MergedPRs(ctx context.Context, repo forge.RepoRef, commits []string) (map[string][]int, error) {
	search := mergeSearch{forge: f, repo: repo, recorded: map[string]int{}, branches: map[int][]commit{}}
	merged := map[string][]int{}
	missing := map[string]bool{}
	for _, sha := range commits {
		number, err := search.recordedPR(ctx, sha)
		if err != nil {
			return nil, err
		}
		if number > 0 {
			merged[sha] = []int{number}
		} else {
			missing[sha] = true
		}
	}
	if len(missing) == 0 {
		return merged, nil
	}
	line, landed, err := search.history(ctx, missing)
	if err != nil {
		return nil, err
	}
	for sha := range missing {
		at, ok := landed[sha]
		if !ok {
			continue
		}
		var number int
		if line[at].SHA == sha {
			number, err = search.rebasedPR(ctx, line, at)
		} else {
			number, err = search.recordedPR(ctx, line[at].SHA)
		}
		if err != nil {
			return nil, err
		}
		if number > 0 {
			merged[sha] = []int{number}
		}
	}
	return merged, nil
}

// mergeSearch keeps each answer, because the commits of one file share merges.
type mergeSearch struct {
	forge    *Forge
	repo     forge.RepoRef
	recorded map[string]int
	branches map[int][]commit
}

// recordedPR is 0 when Forgejo records no merge for the commit.
func (s mergeSearch) recordedPR(ctx context.Context, sha string) (int, error) {
	if number, ok := s.recorded[sha]; ok {
		return number, nil
	}
	var found pull
	err := s.forge.client.do(ctx, http.MethodGet, repoPath(s.repo)+"/commits/"+url.PathEscape(sha)+"/pull", nil, nil, &found)
	if err != nil && !forge.IsNotFound(err) {
		return 0, err
	}
	if err != nil || !found.Merged {
		found.Number = 0
	}
	s.recorded[sha] = found.Number
	return found.Number, nil
}

// history reads the default branch back to the last of the wanted commits, and
// no more than maxListPages pages. The line is the branch's own commits, newest
// first, by first parents. landed says where in the line each commit came in:
// at itself, or at the merge that brought it in.
func (s mergeSearch) history(ctx context.Context, wanted map[string]bool) (line []commit, landed map[string]int, err error) {
	settings, err := s.forge.client.repository(ctx, s.repo)
	if err != nil {
		return nil, nil, err
	}
	seen := 0
	query := url.Values{"sha": {settings.DefaultBranch}, "stat": {"false"}, "verification": {"false"}, "files": {"false"}}
	found, err := list(ctx, s.forge.client, repoPath(s.repo)+"/commits", query, maxListPages, func(each commit) bool {
		if wanted[each.SHA] {
			seen++
		}
		return seen == len(wanted)
	})
	if err != nil && !errors.Is(err, errLongList) {
		return nil, nil, err
	}
	if len(found) == 0 {
		return nil, nil, nil
	}
	known := make(map[string]commit, len(found))
	for _, each := range found {
		known[each.SHA] = each
	}
	landed = map[string]int{}
	for at, ok := found[0], true; ok; {
		landed[at.SHA] = len(line)
		line = append(line, at)
		if len(at.Parents) == 0 {
			break
		}
		at, ok = known[at.Parents[0].SHA]
	}
	// From the oldest merge up, so a commit counts for the first merge that
	// brought it in.
	for at := len(line) - 1; at >= 0; at-- {
		var next []string
		for _, parent := range line[at].Parents {
			next = append(next, parent.SHA)
		}
		for len(next) > 0 {
			sha := next[len(next)-1]
			next = next[:len(next)-1]
			each, ok := known[sha]
			if _, done := landed[sha]; done || !ok {
				continue
			}
			landed[sha] = at
			for _, parent := range each.Parents {
				next = append(next, parent.SHA)
			}
		}
	}
	return line, landed, nil
}

// rebasedPR finds the pull request that a commit on the line was rebased from,
// or 0. Forgejo records the last commit of the rebase, so the next recorded
// commit on the line names the only candidate. A direct push can be there too,
// so the commit must also be one of the pull request's own commits.
func (s mergeSearch) rebasedPR(ctx context.Context, line []commit, at int) (int, error) {
	for next := at - 1; next >= max(0, at-maxRebased); next-- {
		number, err := s.recordedPR(ctx, line[next].SHA)
		if err != nil {
			return 0, err
		}
		if number == 0 {
			continue
		}
		branch, ok := s.branches[number]
		if !ok {
			if branch, err = s.forge.client.pullCommits(ctx, s.repo, number); err != nil {
				return 0, err
			}
			s.branches[number] = branch
		}
		for _, each := range branch {
			if each.sameChange(line[at]) {
				return number, nil
			}
		}
		return 0, nil
	}
	return 0, nil
}

// sameChange says whether two commits are one, or one is a rebase of the other.
// A rebase keeps the author date and the message.
func (c commit) sameChange(other commit) bool {
	return c.SHA == other.SHA || c.Commit.Message == other.Commit.Message && c.Commit.Author.Date.Equal(other.Commit.Author.Date)
}
