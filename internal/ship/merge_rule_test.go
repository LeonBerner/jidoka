package ship

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/forge"
)

// The merge rule, searched against the real NewWatch and LookOnce. Every hand-off
// starts a watch. Then the search looks at a fake pull request in every state it
// can reach. It tries every answer that the forge can give to each call that a
// look makes.
// .jidoka/verify/merge-rule/SKILL.md states the properties and the bounds.

const (
	mergeRule   = "a merge needs auto-merge, a low-risk gate and passing checks at the head"
	stewardRule = "PR Steward never overwrites a commit a person pushed"
)

// A head is named for who made it: the review, Jidoka's branch update n, or a
// person's push n.
const reviewed = "reviewed"

func updateHead(n int) string { return fmt.Sprintf("update%d", n) }
func pushHead(n int) string   { return fmt.Sprintf("push%d", n) }
func pushed(head string) bool { return strings.HasPrefix(head, "push") }

// maxPushes bounds a person's pushes. Only a watch that names no head keeps
// looking after one.
const maxPushes = 2

// checks is what CI reports on the head so far. It only grows: a check
// registers, then passes or fails.
type checks int

const (
	noChecks checks = iota
	lintPassed
	testRunning
	allPassed
	testFailed
)

func (c checks) String() string {
	return [...]string{"none", "lint passed", "test running", "all passed", "test failed"}[c]
}

func (c checks) list() []forge.Check {
	lint := forge.Check{Name: "lint", State: forge.CheckPass}
	switch c {
	case lintPassed:
		return []forge.Check{lint}
	case testRunning:
		return []forge.Check{{Name: "test", State: forge.CheckPending}, lint}
	case allPassed:
		return []forge.Check{{Name: "test", State: forge.CheckPass}, lint}
	case testFailed:
		return []forge.Check{{Name: "test", State: forge.CheckFail}, lint}
	}
	return nil
}

// passedWith reports whether every check in c passed and every check in seen
// is among them. Each set of names holds the one before it.
func (c checks) passedWith(seen checks) bool {
	registered := func(c checks) int { return min(int(c), 2) }
	return c != testRunning && c != testFailed && registered(c) >= registered(seen)
}

// pull is the pull request as the fake forge holds it between looks.
type pull struct {
	head    string
	checks  checks
	merge   forge.MergeState
	updates int
	// landing is set from a branch update until the forge shows its head.
	landing bool
	// seen are the checks on the head the last branch update replaced.
	seen    checks
	pushes  int
	parents [2]string
	// patch is the forge's diff of the head against the base.
	patch string
}

// baseHead is the base branch's head, which a branch update merges in.
const baseHead = "base"

// push has a person push a commit on top of the branch. The commit leaves the
// branch's diff as it was, as an empty commit does. So only its parents tell it
// from the head under it. While a branch update lands, the branch already ends
// in the update's commit, though no look saw it.
func (p *pull) push(checks checks, merge forge.MergeState) {
	parent := p.head
	if p.landing {
		parent, p.patch = updateHead(p.updates), updatedEdit
	}
	p.pushes++
	p.head, p.parents, p.checks, p.merge, p.landing = pushHead(p.pushes), [2]string{parent}, checks, merge, false
}

type event struct {
	label string
	wait  time.Duration
	apply func(*pull)
}

func events(p pull) []event {
	all := []event{{label: "a minute passes", wait: time.Minute}, {label: "three minutes pass", wait: 3 * time.Minute}}
	if p.checks < allPassed {
		for c := p.checks + 1; c <= testFailed; c++ {
			all = append(all, event{"checks: " + c.String(), time.Minute, func(p *pull) { p.checks = c }})
		}
	}
	for _, merge := range []forge.MergeState{forge.MergeReady, forge.MergeBlocked, forge.MergeBehind, forge.MergeUnknown, forge.MergeConflicting} {
		if merge != p.merge {
			all = append(all, event{"merge state: " + string(merge), time.Minute, func(p *pull) { p.merge = merge }})
		}
	}
	if p.landing {
		all = append(all, event{"the branch update's head shows", time.Minute, func(p *pull) {
			p.head, p.parents, p.patch, p.checks, p.merge, p.landing = updateHead(p.updates), [2]string{p.head, baseHead}, updatedEdit, noChecks, forge.MergeReady, false
		}})
		// A merge of the old head and the base that a person made has the
		// parents of the update's own merge. So only its diff tells it apart.
		if p.pushes < maxPushes {
			all = append(all, event{"a person pushes a merge of the old head and the base with edits of their own", time.Minute, func(p *pull) {
				p.pushes++
				p.head, p.parents, p.patch, p.checks, p.merge, p.landing = pushHead(p.pushes), [2]string{p.head, baseHead}, personEdit, noChecks, forge.MergeReady, false
			}})
		}
	}
	// A person may push at any time, even while a branch update lands.
	if p.pushes < maxPushes {
		for _, after := range []struct {
			label  string
			checks checks
			merge  forge.MergeState
		}{
			{"", noChecks, p.merge},
			{", and its test fails", testFailed, p.merge},
			{", and its checks pass", allPassed, p.merge},
			{", and it conflicts with the base", noChecks, forge.MergeConflicting},
		} {
			all = append(all, event{"a person pushes" + after.label, time.Minute, func(p *pull) { p.push(after.checks, after.merge) }})
		}
	}
	return all
}

// The diffs that the forge shows. codeEdit is the reviewed edit, and
// updatedEdit is the same edit at other lines after a branch update.
// personEdit is the edit with a person's own added, and workflowEdit is a
// tripwire hit.
const (
	codeEdit     = "diff --git a/main.go b/main.go\n--- a/main.go\n+++ b/main.go\n@@ -1 +1 @@\n-package main\n+package main // edited\n"
	updatedEdit  = "diff --git a/main.go b/main.go\n--- a/main.go\n+++ b/main.go\n@@ -1,2 +1,2 @@\n-package main\n+package main // edited\n import \"os\"\n"
	personEdit   = "diff --git a/main.go b/main.go\n--- a/main.go\n+++ b/main.go\n@@ -1 +1,2 @@\n-package main\n+package main // edited\n+import \"net\"\n"
	workflowEdit = "diff --git a/.github/workflows/ci.yml b/.github/workflows/ci.yml\n--- a/.github/workflows/ci.yml\n+++ b/.github/workflows/ci.yml\n@@ -1 +1 @@\n-on: push\n+on: pull_request\n"
)

// The forge's answers to the calls a look makes. An answer that has a person
// push is last, so it can be left out once the person pushed enough.
var (
	diffAnswers   = []string{"clean", "a tripwire hit", "unreadable"}
	mergeAnswers  = []string{"merged", "refused", "refused, then behind", "refused, then conflicting", "refused, then unknown", "refused after a person's push"}
	updateAnswers = []string{"updated", "refused: conflict", "refused", "refused: conflict after a person's push"}
)

type mergeCall struct {
	head   string
	pull   pull
	diff   string
	merged bool
}

// fakePull is the forge for one look. Diff, Merge and UpdateBranch answer from
// script, in the order the look calls them, so the search can try each answer.
type fakePull struct {
	pull
	script []int
	asked  []int
	said   []string
	diff   string
	merges []mergeCall
}

func (f *fakePull) answer(answers []string, canPush bool) string {
	options := len(answers)
	if canPush && f.pushes >= maxPushes {
		options--
	}
	choice := 0
	if len(f.asked) < len(f.script) {
		choice = f.script[len(f.asked)]
	}
	f.asked = append(f.asked, options)
	f.said = append(f.said, answers[choice])
	return answers[choice]
}

func (f *fakePull) Name() string { return "GitHub" }

func (f *fakePull) Read(context.Context) (forge.PullRequest, error) {
	return forge.PullRequest{Number: 7, URL: "https://github.com/o/r/pull/7", State: forge.PROpen, MergeState: f.merge, HeadSHA: f.head}, nil
}

func (f *fakePull) Checks(context.Context) ([]forge.Check, error) { return f.checks.list(), nil }

func (*fakePull) UnmetRules(context.Context, forge.Account) ([]string, error) { return nil, nil }

func (*fakePull) CheckOutput(context.Context, forge.Check) (forge.CheckOutput, error) {
	return forge.CheckOutput{}, forge.ErrNoCheckOutput
}

// RerunCheck cannot, so a cancelled check is a failure here as it is on a
// forge with no reruns.
func (*fakePull) RerunCheck(context.Context, forge.Check) error { return forge.ErrCannotRerun }

func (f *fakePull) Parents(_ context.Context, sha string) ([]string, error) {
	if sha != f.head {
		return nil, fmt.Errorf("asked for the parents of %s, not of the head %s", sha, f.head)
	}
	return slices.DeleteFunc(slices.Clone(f.parents[:]), func(parent string) bool { return parent == "" }), nil
}

func (f *fakePull) OnBase(_ context.Context, sha string) (bool, error) { return sha == baseHead, nil }

func (f *fakePull) Diff(context.Context) (string, error) {
	f.diff = f.answer(diffAnswers, false)
	switch f.diff {
	case "a tripwire hit":
		return workflowEdit, nil
	case "unreadable":
		return "", forge.Classify(forge.Permanent, errors.New("the diff is too large"))
	}
	return f.patch, nil
}

func (f *fakePull) Merge(_ context.Context, head string) (string, error) {
	call := mergeCall{head: head, pull: f.pull, diff: f.diff}
	answer := f.answer(mergeAnswers, true)
	call.merged = answer == "merged"
	f.merges = append(f.merges, call)
	switch answer {
	case "merged":
		return "landed", nil
	case "refused, then behind":
		f.merge = forge.MergeBehind
	case "refused, then conflicting":
		f.merge = forge.MergeConflicting
	case "refused, then unknown":
		f.merge = forge.MergeUnknown
	case "refused after a person's push":
		f.push(noChecks, f.merge)
	}
	return "", errors.New("the base branch moved")
}

func (f *fakePull) UpdateBranch(context.Context) error {
	conflict := forge.Classify(forge.Conflict, errors.New("merge conflict between base and head"))
	switch f.answer(updateAnswers, true) {
	case "refused: conflict":
		return conflict
	case "refused":
		return forge.Classify(forge.Permanent, errors.New("the branch is protected"))
	case "refused: conflict after a person's push":
		f.push(noChecks, f.merge)
		return conflict
	}
	f.updates++
	f.landing, f.seen = true, f.checks
	return nil
}

func (f *fakePull) describe(look Look) string {
	text := "look: " + look.Outcome
	if look.Log != "" {
		text += " (" + look.Log + ")"
	}
	if len(f.said) > 0 {
		text += "; the forge answered " + strings.Join(f.said, ", ")
	}
	if look.Steward != nil {
		text += "; PR Steward is offered a fix run"
	}
	return text
}

// node is one state of the search. It holds the pull request and the watch
// that the control plane keeps. It also holds the time of the look that left
// them, and how they came about.
type node struct {
	pull  pull
	watch Watch
	now   time.Time
	trace []string
}

// state is a node with each time reduced to how long ago its wait began,
// capped at StartGrace, the longest any wait lasts. LookOnce reads them so.
type state struct {
	pull
	hold, head, oldHead, oldEdits, seen string
	updates                             int
	since, unknown                      time.Duration
}

func stateOf(n node) state {
	unknown := time.Duration(-1)
	if !n.watch.UnknownSince.IsZero() {
		unknown = min(n.now.Sub(n.watch.UnknownSince), StartGrace)
	}
	return state{
		pull: n.pull, hold: n.watch.Hold, head: n.watch.Head, oldHead: n.watch.OldHead, oldEdits: n.watch.OldEdits,
		seen: strings.Join(n.watch.Seen, ","), updates: n.watch.Updates,
		since: min(n.now.Sub(n.watch.Since), StartGrace), unknown: unknown,
	}
}

type observed struct {
	before pull
	watch  Watch
	fake   *fakePull
	look   Look
	trace  []string
}

// explore looks at the pull request from watch in every state the search
// reaches, and calls visit with each look. It returns how many looks it took.
func explore(t *testing.T, watch Watch, visit func(observed)) int {
	t.Helper()
	start := node{pull: pull{head: reviewed, merge: forge.MergeReady, patch: codeEdit}, watch: watch, now: watch.Since}
	visited := map[state]bool{stateOf(start): true}
	queue := []node{start}
	looks := 0
	for len(queue) > 0 {
		at := queue[0]
		queue = queue[1:]
		for _, ev := range events(at.pull) {
			before := at.pull
			if ev.apply != nil {
				ev.apply(&before)
			}
			now := at.now.Add(ev.wait)
			eachAnswer(t, before, at.watch, now, func(fake *fakePull, look Look) {
				looks++
				trace := append(slices.Clip(at.trace), ev.label+"; "+fake.describe(look))
				visit(observed{before: before, watch: at.watch, fake: fake, look: look, trace: trace})
				if look.Outcome != Waiting {
					return
				}
				next := node{pull: fake.pull, watch: look.Watch, now: now, trace: trace}
				if key := stateOf(next); !visited[key] {
					visited[key] = true
					queue = append(queue, next)
				}
			})
		}
	}
	return looks
}

func eachAnswer(t *testing.T, p pull, watch Watch, now time.Time, visit func(*fakePull, Look)) {
	t.Helper()
	var walk func(script []int)
	walk = func(script []int) {
		fake := &fakePull{pull: p, script: script}
		look, err := LookOnce(t.Context(), fake, watch, now)
		if err != nil {
			t.Fatalf("LookOnce returned %v, which no fake answer is meant to cause", err)
		}
		visit(fake, look)
		for i := len(script); i < len(fake.asked); i++ {
			for answer := 1; answer < fake.asked[i]; answer++ {
				walk(append(append(slices.Clone(script), make([]int, i-len(script))...), answer))
			}
		}
	}
	walk(nil)
}

// autoMerge is the project's, as the control plane reads it.
type handOff struct {
	autoMerge bool
	request   runnerv1.Ship
}

func (h handOff) String() string {
	return fmt.Sprintf("auto-merge %t, %+v", h.autoMerge, h.request)
}

// allowed is the merge rule as the first property states it, apart from Blocker.
func (h handOff) allowed() bool {
	r := h.request
	gate := r.MergeGateDecision == "" && r.MergeGateRisk == "" || r.MergeGateDecision == GateApprove && r.MergeGateRisk == RiskLow
	review := r.Verdict == Accepted || r.Verdict == "" && r.WithoutReview
	return h.autoMerge && r.Hold == "" && gate && review && r.Head == reviewed
}

func handOffs() []handOff {
	gates := [][2]string{{"", ""}}
	for _, decision := range []string{GateApprove, GateHumanReview} {
		for _, risk := range []string{RiskLow, RiskMedium, RiskHigh} {
			gates = append(gates, [2]string{decision, risk})
		}
	}
	var all []handOff
	for _, autoMerge := range []bool{false, true} {
		for _, hold := range []string{"", ErrHeadMoved.Error()} {
			for _, gate := range gates {
				for _, verdict := range []string{"", Accepted, RevisionNeeded, HumanDecisionNeeded} {
					for _, withoutReview := range []bool{false, true} {
						for _, head := range []string{reviewed, ""} {
							request := runnerv1.Ship{Verdict: verdict, WithoutReview: withoutReview, Hold: hold, Head: head, MergeGateDecision: gate[0], MergeGateRisk: gate[1]}
							if gate[0] != "" {
								request.MergeGateReason = "judged the diff"
							}
							all = append(all, handOff{autoMerge, request})
						}
					}
				}
			}
		}
	}
	return all
}

// root is what NewWatch keeps of a hand-off. Hand-offs with one root share a
// search, because LookOnce reads nothing else of them.
type root struct{ hold, head string }

var handedOverAt = time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)

// roots groups the hand-offs by the watch each starts, in a fixed order.
func roots(all []handOff) ([]root, map[root][]handOff) {
	byRoot := map[root][]handOff{}
	for _, h := range all {
		watch := NewWatch(h.autoMerge, h.request, handedOverAt)
		key := root{watch.Hold, watch.Head}
		byRoot[key] = append(byRoot[key], h)
	}
	keys := make([]root, 0, len(byRoot))
	for key := range byRoot {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i].hold+keys[i].head < keys[j].hold+keys[j].head })
	return keys, byRoot
}

func (r root) watch() Watch { return Watch{Hold: r.hold, Head: r.head, Since: handedOverAt} }

// witnesses are paths the search must reach, so a property cannot hold because
// the search never reached what it constrains.
type witnesses map[string]bool

func (w witnesses) see(name string, reached bool) {
	w[name] = w[name] || reached
}

func (w witnesses) require(t *testing.T, property string) {
	t.Helper()
	for name, reached := range w {
		if !reached {
			t.Errorf("%s: the search never reached %s, so it proves nothing about it", property, name)
		}
	}
}

func broken(property, what string, trace []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s: broken: %s\n", property, what)
	for i, step := range trace {
		fmt.Fprintf(&b, "  %d. %s\n", i+1, step)
	}
	return b.String()
}

func requireTripwireHit(t *testing.T) {
	t.Helper()
	if len(TripwireFindings(workflowEdit)) == 0 || len(TripwireFindings(codeEdit)) != 0 || len(TripwireFindings(updatedEdit)) != 0 || len(TripwireFindings(personEdit)) != 0 {
		t.Fatal("the search's tripwire hit must be one TripwireFindings reports, and its clean diffs ones it does not")
	}
}

func (c mergeCall) problem() string {
	switch {
	case c.head != c.pull.head:
		return fmt.Sprintf("Merge named %q while the head was %s", c.head, c.pull.head)
	case pushed(c.head):
		return fmt.Sprintf("Merge named %s, a commit a person pushed", c.head)
	case !c.pull.checks.passedWith(c.pull.seen):
		return fmt.Sprintf("Merge was called with checks %q at the head and %q on the head before the branch update", c.pull.checks, c.pull.seen)
	case c.diff != "clean":
		return "Merge was called after the diff was " + cmp.Or(c.diff, "never read")
	}
	return ""
}

func TestMergeRuleMergesOnlyAnApprovedHeadWithPassingChecks(t *testing.T) {
	requireTripwireHit(t)
	keys, byRoot := roots(handOffs())
	found := witnesses{
		"a merge of the reviewed head":                             false,
		"a merge of a head a branch update made":                   false,
		"a merge that waited for the checks seen before an update": false,
		"a refused merge":                                          false,
		"a tripwire hit that left the pull request open":           false,
		"a held hand-off whose checks passed":                      false,
		"checks that did not come back after an update":            false,
		"a branch that fell behind after three updates, left open": false,
		"a hand-off that may merge, left open by a person's push":  false,
		"a person's push while a branch update landed, left open":  false,
		"a person's merge of the old head and the base, left open": false,
	}
	looks := 0
	for _, key := range keys {
		var firstMerge []string
		looks += explore(t, key.watch(), func(o observed) {
			for _, call := range o.fake.merges {
				if problem := call.problem(); problem != "" {
					t.Fatal(broken(mergeRule, problem, o.trace))
				}
				if firstMerge == nil {
					firstMerge = o.trace
				}
				found.see("a merge of the reviewed head", call.merged && call.head == reviewed)
				found.see("a merge of a head a branch update made", call.merged && strings.HasPrefix(call.head, "update"))
				found.see("a merge that waited for the checks seen before an update", call.merged && call.pull.seen != noChecks)
				found.see("a refused merge", !call.merged)
			}
			found.see("a tripwire hit that left the pull request open", o.fake.diff == "a tripwire hit" && o.look.Outcome == LeftOpen)
			found.see("a held hand-off whose checks passed", key.hold != "" && o.before.checks == allPassed && o.look.Outcome == LeftOpen)
			found.see("checks that did not come back after an update", o.before.updates > 0 && !o.before.checks.passedWith(o.before.seen) && o.before.checks != testRunning && o.look.Outcome == LeftOpen)
			found.see("a branch that fell behind after three updates, left open", o.before.updates == maxBranchUpdates && o.before.merge == forge.MergeBehind && o.look.Outcome == LeftOpen)
			found.see("a hand-off that may merge, left open by a person's push", key.hold == "" && key.head != "" && pushed(o.fake.head) && o.look.Outcome == LeftOpen)
			found.see("a person's push while a branch update landed, left open", o.watch.OldHead != "" && pushed(o.before.head) && o.look.Outcome == LeftOpen)
			found.see("a person's merge of the old head and the base, left open", o.watch.OldHead != "" && pushed(o.before.head) && o.before.parents == [2]string{o.watch.OldHead, baseHead} && slices.Equal(o.fake.said, []string{"clean"}) && o.look.Outcome == LeftOpen)
		})
		if firstMerge == nil {
			continue
		}
		for _, h := range byRoot[key] {
			if !h.allowed() {
				t.Fatal(broken(mergeRule, "a look called Merge on a pull request handed over with "+h.String(), firstMerge))
			}
		}
	}
	found.require(t, mergeRule)
	t.Logf("%d hand-offs, %d watches, %d looks", len(handOffs()), len(keys), looks)
}

func TestMergeRuleOffersPRStewardOnlyAHeadJidokaMayMerge(t *testing.T) {
	keys, _ := roots(handOffs())
	found := witnesses{
		"a fix run for a failed check":                          false,
		"a fix run for a conflict":                              false,
		"a fix run for a branch update that conflicted":         false,
		"a fix run at a head a branch update made":              false,
		"a commit a person pushed, left for them":               false,
		"a person's push whose test failed, left for them":      false,
		"a person's push that conflicts, left for them":         false,
		"a branch update that conflicted after a person's push": false,
		"a person's push while a branch update landed, left":    false,
	}
	looks := 0
	for _, key := range keys {
		if key.head == "" {
			// The control plane names the merge gate run's head in every
			// hand-off, so no watch it starts names none. The engine's test
			// of this property checks that.
			continue
		}
		looks += explore(t, key.watch(), func(o observed) {
			steward := o.look.Steward
			if steward != nil && pushed(o.fake.head) {
				t.Fatal(broken(stewardRule, "a look offered PR Steward a fix run on "+o.fake.head+", a commit a person pushed", o.trace))
			}
			leftForThem := steward == nil && pushed(o.fake.head) && o.look.Outcome == LeftOpen
			found.see("a fix run for a failed check", steward != nil && steward.Reason == StewardCheckFailed)
			found.see("a fix run for a conflict", steward != nil && steward.Reason == StewardMergeConflict)
			found.see("a fix run for a branch update that conflicted", steward != nil && slices.Contains(o.fake.said, "refused: conflict"))
			found.see("a fix run at a head a branch update made", steward != nil && strings.HasPrefix(o.fake.head, "update"))
			found.see("a commit a person pushed, left for them", leftForThem)
			found.see("a person's push whose test failed, left for them", leftForThem && o.fake.checks == testFailed)
			found.see("a person's push that conflicts, left for them", leftForThem && o.fake.merge == forge.MergeConflicting)
			found.see("a branch update that conflicted after a person's push", leftForThem && slices.Contains(o.fake.said, "refused: conflict after a person's push"))
			found.see("a person's push while a branch update landed, left", leftForThem && o.watch.OldHead != "" && pushed(o.before.head))
		})
	}
	requireAPushWithoutForce(t)
	found.require(t, stewardRule)
	t.Logf("%d looks", looks)
}

// The fix run PR Steward queues pushes with Push. A push without force is
// refused when a person pushed after the run's checkout, so their commit stays.
func requireAPushWithoutForce(t *testing.T) {
	t.Helper()
	var args []string
	git := func(_ context.Context, _ io.Writer, given ...string) (string, error) {
		args = given
		return "", nil
	}
	if err := Push(t.Context(), PushOptions{Git: git}); err != nil {
		t.Fatal(err)
	}
	for _, arg := range args {
		short := strings.HasPrefix(arg, "-") && !strings.HasPrefix(arg, "--")
		if short && strings.Contains(arg, "f") || strings.HasPrefix(arg, "--force") || strings.HasPrefix(arg, "+") || arg == "--mirror" {
			t.Fatalf("%s: broken: Push runs git %s, which can replace a commit a person pushed", stewardRule, strings.Join(args, " "))
		}
	}
}
