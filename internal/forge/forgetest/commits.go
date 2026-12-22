package forgetest

import (
	"slices"
	"strings"
	"testing"

	"github.com/LeonBerner/jidoka/internal/forge"
)

func mergedPRs(t *testing.T, h Host) {
	remote, work := newRemote(t)
	commit := func(message string) string {
		t.Helper()
		Git(t, work, "commit", "--quiet", "--allow-empty", "-m", message)
		return Git(t, work, "rev-parse", "HEAD")
	}
	// branch commits twice to a new branch, and goes back to main.
	branch := func(name string) (base, first, second string) {
		t.Helper()
		base = Git(t, work, "rev-parse", "HEAD")
		Git(t, work, "switch", "--quiet", "-c", name)
		first, second = commit(name+" starts"), commit(name+" ends\n\nWith a body.")
		Git(t, work, "switch", "--quiet", "main")
		return base, first, second
	}
	pick := func(sha string) string {
		t.Helper()
		Git(t, work, "cherry-pick", "--allow-empty", sha)
		return Git(t, work, "rev-parse", "HEAD")
	}

	start := commit("init")
	mergeBase, mergeFirst, mergeSecond := branch("jidoka/j_1")
	Git(t, work, "merge", "--quiet", "--no-ff", "--no-edit", "jidoka/j_1")
	merge := Git(t, work, "rev-parse", "HEAD")
	pushed := commit("a direct push")
	squashBase, squashFirst, squashSecond := branch("jidoka/j_2")
	squash := commit("the squash")
	pushedBeforeRebase := commit("a direct push before the rebase")
	rebaseBase, rebaseFirst, rebaseSecond := branch("jidoka/j_3")
	moved := commit("the base moves")
	rebasedFirst, rebasedSecond := pick(rebaseFirst), pick(rebaseSecond)
	_, openFirst, _ := branch("jidoka/j_4")
	last := commit("a direct push at the end")
	Git(t, work, "push", "--quiet", remote, "--all")
	h.SetRemote(remote)

	merged := h.AddPull("jidoka/j_1", forge.PRMerged, false)
	h.Land(merged, Landing{MergeSHA: merge, Brought: []string{mergeFirst, mergeSecond, merge}, Head: mergeSecond, MergeBase: mergeBase})
	squashed := h.AddPull("jidoka/j_2", forge.PRMerged, false)
	h.Land(squashed, Landing{MergeSHA: squash, Brought: []string{squash}, Head: squashSecond, MergeBase: squashBase})
	rebased := h.AddPull("jidoka/j_3", forge.PRMerged, false)
	h.Land(rebased, Landing{MergeSHA: rebasedSecond, Brought: []string{rebasedFirst, rebasedSecond}, Head: rebaseSecond, MergeBase: rebaseBase})
	h.AddPull("jidoka/j_4", forge.PROpen, false)

	want := map[string]int{
		mergeFirst: merged, mergeSecond: merged, merge: merged,
		squash:       squashed,
		rebasedFirst: rebased, rebasedSecond: rebased,
	}
	commits := []string{start, pushed, squashFirst, pushedBeforeRebase, moved, openFirst, last, strings.Repeat("0", 40)}
	for sha := range want {
		commits = append(commits, sha)
	}
	found, err := h.Forge().MergedPRs(t.Context(), h.Repo(), commits)
	if err != nil {
		t.Fatal(err)
	}
	for _, sha := range commits {
		var numbers []int
		if number := want[sha]; number > 0 {
			numbers = []int{number}
		}
		if !slices.Equal(found[sha], numbers) {
			t.Errorf("MergedPRs(%q) = %v, want %v", Git(t, work, "log", "-1", "--format=%s", "--ignore-missing", sha), found[sha], numbers)
		}
	}

	h.FailLookups()
	if _, err := h.Forge().MergedPRs(t.Context(), h.Repo(), []string{merge}); !forge.IsTransient(err) {
		t.Errorf("MergedPRs while the forge fails: err = %v, want a transient failure", err)
	}
}
