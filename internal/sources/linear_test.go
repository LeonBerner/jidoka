package sources

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/LeonBerner/jidoka/internal/engine"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/orchestrator"
)

const appUser = "app-user"

type fakeIssue struct {
	linearIssue
	actor    string
	assignee string
	delegate string
	state    string
}

// givenToApp is whether a query's filter matches the issue as Linear would.
// The issue is the app's if the app is its assignee, or its delegate when the
// query asks for the delegate too.
func (issue *fakeIssue) givenToApp(query string) bool {
	return issue.assignee == appUser || (issue.delegate == appUser && strings.Contains(query, `delegate: {id: {eq: "app-user"}}`))
}

// fakeStates is every fake team's board. In Review is a second started state.
var fakeStates = []linearState{
	{ID: "s-backlog", Name: "Backlog", Type: "backlog", Position: 0},
	{ID: "s-todo", Name: "Todo", Type: "unstarted", Position: 1},
	{ID: "s-progress", Name: "In Progress", Type: "started", Position: 2},
	{ID: "s-review", Name: "In Review", Type: "started", Position: 3},
	{ID: "s-done", Name: "Done", Type: "completed", Position: 4},
}

func stateType(id string) string {
	for _, state := range fakeStates {
		if state.ID == id {
			return state.Type
		}
	}
	return ""
}

// fakeLinear answers the calls Jidoka makes to Linear's GraphQL API.
type fakeLinear struct {
	mu       sync.Mutex
	issues   []fakeIssue
	comments map[string][]string
	limited  int
	// brokenMoves is how many issueUpdate calls fail before one works.
	brokenMoves int
	moves       int
	queries     []string
	auth        string
	// revoked are Authorization headers Linear answers with a 401.
	revoked map[string]bool
	// replies are comments people left, as Linear would list them.
	replies []fakeReply
	// brokenComments are issues whose comments Linear rejects.
	brokenComments map[string]bool
	// commentIDs are the IDs clients gave their comments. Linear refuses a second
	// create with the same ID.
	commentIDs map[string]bool
	// created is called when Linear has created a comment, before it answers.
	created func()
	// lostAnswers is how many comment creates Linear makes and then fails to answer.
	lostAnswers int
	// endlessReplies makes a replies query with no upper time bound page on
	// for ever, as a huge backlog would.
	endlessReplies bool
	// oldestFirst lists each issue's history oldest first, an order Linear
	// does not promise against.
	oldestFirst bool
	// noReview leaves In Review off every team's board.
	noReview bool
}

type fakeReply struct {
	issue, user, body string
	at                time.Time
}

var createdInQuery = regexp.MustCompile(`createdAt: \{gt: "([^"]+)"`)
var untilInQuery = regexp.MustCompile(`lte: "([^"]+)"`)

// reply adds a comment that user left on an issue.
func (f *fakeLinear) reply(issue, user, body string, at time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.replies = append(f.replies, fakeReply{issue: issue, user: user, body: body, at: at})
}

var sinceInQuery = regexp.MustCompile(`updatedAt: \{gt: "([^"]+)"\}`)

func (f *fakeLinear) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.auth = r.Header.Get("Authorization")
	var request struct {
		Query     string         `json:"query"`
		Variables map[string]any `json:"variables"`
	}
	_ = json.NewDecoder(r.Body).Decode(&request)
	f.queries = append(f.queries, request.Query)
	if f.revoked[f.auth] {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"errors":[{"message":"Authentication required, not authenticated","extensions":{"code":"AUTHENTICATION_ERROR"}}]}`))
		return
	}
	if f.limited > 0 {
		f.limited--
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"errors":[{"message":"slow down","extensions":{"code":"RATELIMITED"}}]}`))
		return
	}
	answer := func(data any) { _ = json.NewEncoder(w).Encode(map[string]any{"data": data}) }
	switch {
	case strings.Contains(request.Query, "issueUpdate"):
		if f.brokenMoves > 0 {
			f.brokenMoves--
			_, _ = w.Write([]byte(`{"errors":[{"message":"something broke"}]}`))
			return
		}
		f.moves++
		issue := f.issue(request.Variables["issue"].(string))
		issue.state = request.Variables["state"].(string)
		answer(map[string]any{"issueUpdate": map[string]any{"success": true}})
		return
	case strings.Contains(request.Query, "TeamStates"):
		states := slices.DeleteFunc(slices.Clone(fakeStates), func(state linearState) bool { return f.noReview && state.Name == "In Review" })
		node := map[string]any{"team": map[string]any{"states": map[string]any{"nodes": states}}}
		if issue := f.issue(request.Variables["issue"].(string)); issue != nil && strings.Contains(request.Query, "state { type }") {
			node["state"] = map[string]any{"type": stateType(issue.state)}
		}
		answer(map[string]any{"issue": node})
		return
	case strings.Contains(request.Query, "query States"):
		nodes := []map[string]any{}
		for _, id := range request.Variables["ids"].([]any) {
			if issue := f.issue(id.(string)); issue != nil {
				node := map[string]any{"id": issue.ID, "state": map[string]any{"type": stateType(issue.state)}}
				if issue.assignee != "" {
					node["assignee"] = map[string]any{"id": issue.assignee}
				}
				if issue.delegate != "" && strings.Contains(request.Query, "delegate { id }") {
					node["delegate"] = map[string]any{"id": issue.delegate}
				}
				nodes = append(nodes, node)
			}
		}
		answer(map[string]any{"issues": map[string]any{"nodes": nodes}})
		return
	}
	if strings.Contains(request.Query, "query Replies") {
		since, _ := time.Parse(time.RFC3339Nano, createdInQuery.FindStringSubmatch(request.Query)[1])
		until := time.Time{}
		if match := untilInQuery.FindStringSubmatch(request.Query); match != nil {
			until, _ = time.Parse(time.RFC3339Nano, match[1])
		} else if f.endlessReplies {
			answer(map[string]any{"comments": map[string]any{"nodes": []any{}, "pageInfo": map[string]any{"hasNextPage": true, "endCursor": "more"}}})
			return
		}
		nodes := []map[string]any{}
		// Linear lists the newest first.
		for index := len(f.replies) - 1; index >= 0; index-- {
			reply := f.replies[index]
			if issue := f.issue(reply.issue); issue == nil || !issue.givenToApp(request.Query) || !reply.at.After(since) || (!until.IsZero() && reply.at.After(until)) || reply.user == appUser {
				continue
			}
			node := map[string]any{"id": fmt.Sprintf("c%d", index), "body": reply.body, "createdAt": reply.at, "issue": map[string]any{"id": reply.issue}}
			if reply.user != "" {
				node["user"] = map[string]any{"id": reply.user}
			}
			nodes = append(nodes, node)
		}
		answer(map[string]any{"comments": map[string]any{"nodes": nodes, "pageInfo": map[string]any{"hasNextPage": false}}})
		return
	}
	if strings.Contains(request.Query, "query Comment(") {
		id, _ := request.Variables["id"].(string)
		if !f.commentIDs[id] {
			_, _ = w.Write([]byte(`{"errors":[{"message":"Entity not found: Comment"}]}`))
			return
		}
		answer(map[string]any{"comment": map[string]any{"id": id}})
		return
	}
	if strings.Contains(request.Query, "commentCreate") {
		issue, _ := request.Variables["issue"].(string)
		body, _ := request.Variables["body"].(string)
		if f.brokenComments[issue] {
			_, _ = w.Write([]byte(`{"errors":[{"message":"issue is archived"}]}`))
			return
		}
		if id, ok := request.Variables["id"].(string); ok {
			if f.commentIDs[id] {
				_, _ = w.Write([]byte(`{"errors":[{"message":"duplicate key value violates unique constraint \"Comment_pkey\""}]}`))
				return
			}
			if f.commentIDs == nil {
				f.commentIDs = map[string]bool{}
			}
			f.commentIDs[id] = true
		}
		f.comments[issue] = append(f.comments[issue], body)
		if f.created != nil {
			f.created()
		}
		if f.lostAnswers > 0 {
			f.lostAnswers--
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		_, _ = w.Write([]byte(`{"data":{"commentCreate":{"success":true}}}`))
		return
	}
	since, _ := time.Parse(time.RFC3339Nano, sinceInQuery.FindStringSubmatch(request.Query)[1])
	nodes := []linearIssue{}
	for _, issue := range f.issues {
		if issue.givenToApp(request.Query) && issue.UpdatedAt.After(since) {
			node := issue.linearIssue
			if !strings.Contains(request.Query, "creator { id }") {
				node.Creator = nil
			}
			if !strings.Contains(request.Query, "labels { nodes { id name } }") {
				node.Labels.Nodes = nil
			}
			// Linear lists the newest history first and leaves out the rest.
			history := slices.Clone(node.History.Nodes)
			if !f.oldestFirst {
				slices.Reverse(history)
			}
			node.History.Nodes = history[:min(len(history), linearHistory)]
			node.History.PageInfo.HasNextPage = len(history) > linearHistory && strings.Contains(request.Query, "pageInfo { hasNextPage } } }")
			nodes = append(nodes, node)
		}
	}
	// Linear lists the most recently updated first.
	for a, b := 0, len(nodes)-1; a < b; a, b = a+1, b-1 {
		nodes[a], nodes[b] = nodes[b], nodes[a]
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"issues": map[string]any{"nodes": nodes, "pageInfo": map[string]any{"hasNextPage": false}}}})
}

func (f *fakeLinear) issue(id string) *fakeIssue {
	for index := range f.issues {
		if f.issues[index].ID == id {
			return &f.issues[index]
		}
	}
	return nil
}

// set changes an issue as a person in Linear would.
func (f *fakeLinear) set(id string, change func(*fakeIssue)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change(f.issue(id))
}

// news is Jidoka's comments on an issue after it said it was on it.
func (f *fakeLinear) news(id string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var kept []string
	for _, comment := range f.comments[id] {
		if comment != acknowledgement {
			kept = append(kept, comment)
		}
	}
	return kept
}

func (f *fakeLinear) stateOf(id string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.issue(id).state
}

// assign adds an issue that actor assigned to the app at the given time, as
// workspaces that assign apps directly do.
func (f *fakeLinear) assign(id, team, actor string, at time.Time) {
	f.add(id, team, actor, at, func(issue *fakeIssue, change *linearChange) {
		issue.assignee = appUser
		change.ToAssigneeID = appUser
	})
}

// delegate adds an issue that actor delegated to the app at the given time.
// The actor stays its assignee, as in Linear.
func (f *fakeLinear) delegate(id, team, actor string, at time.Time) {
	f.add(id, team, actor, at, func(issue *fakeIssue, change *linearChange) {
		issue.assignee = actor
		issue.delegate = appUser
		change.ToDelegate = &linearUser{ID: appUser}
	})
}

// delegateAtCreation adds an issue that creator made already delegated to the
// app at the given time. Linear folds the delegation into the creation, so no
// history entry says who delegated it. With entry, one names the app with no
// actor, as integrations and automations leave.
func (f *fakeLinear) delegateAtCreation(id, team, creator string, at time.Time, entry bool) {
	f.add(id, team, "", at, func(*fakeIssue, *linearChange) {})
	f.set(id, func(issue *fakeIssue) {
		issue.Creator = &linearUser{ID: creator}
		issue.CreatedAt = at
		issue.assignee = creator
		issue.delegate = appUser
		if entry {
			issue.History.Nodes = []linearChange{{CreatedAt: at, ToDelegate: &linearUser{ID: appUser}}}
		}
	})
}

// add adds an issue that actor gave to the app at the given time. Someone
// earlier gave it to the app first. give sets how it was given.
func (f *fakeLinear) add(id, team, actor string, at time.Time, give func(*fakeIssue, *linearChange)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	issue := fakeIssue{actor: actor, state: "s-todo"}
	issue.linearIssue = linearIssue{ID: id, Identifier: strings.ToUpper(team) + "-" + id, Title: "Fix " + id, Description: "The details of " + id, URL: "https://linear.app/x/issue/" + id, UpdatedAt: at}
	issue.Team.Key = team
	earlier := linearChange{CreatedAt: at.Add(-time.Hour), ActorID: "someone-earlier"}
	latest := linearChange{CreatedAt: at, ActorID: actor}
	give(&issue, &earlier)
	give(&issue, &latest)
	if actor != "" {
		issue.History.Nodes = append(issue.History.Nodes, earlier, latest)
	}
	f.issues = append(f.issues, issue)
}

type polling struct {
	poller *Poller
	linear *fakeLinear
	store  *jobstore.Store
	now    time.Time
	log    *bytes.Buffer
	// engine delivers what the jobs store owes the tracker, as it does in the control plane.
	engine *engine.Engine
}

func newPolling(t *testing.T) *polling {
	t.Helper()
	intake, _ := newIntake(t)
	intake.Pipelines = func(name string) (factory.Pipeline, bool) {
		if name == "default" {
			return factory.Pipeline{Name: "default"}, true
		}
		return factory.Pipeline{}, false
	}
	fake := &fakeLinear{comments: map[string][]string{}}
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	p := &polling{linear: fake, store: intake.Store, now: time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC), log: &bytes.Buffer{}}
	p.poller = &Poller{
		Tracker:        &Linear{Token: "lin_oauth_token", AppUserID: appUser, Endpoint: server.URL, Client: server.Client()},
		Rules:          TrackerRules{AllowedUsers: []string{"octo"}, DefaultPipeline: "default", Teams: map[string]string{"ENG": "owner/repo"}},
		Intake:         intake,
		Store:          intake.Store,
		Interval:       time.Minute,
		MaxJobsPerHour: 20,
		Log:            p.log,
		now:            func() time.Time { return p.now },
	}
	intake.Store.SetClock(func() time.Time { return p.now })
	p.engine = newDeliverer(intake.Store, func() time.Time { return p.now }, p.poller.Tracker)
	return p
}

// poll reads the tracker once, then delivers what the jobs owe it.
func (p *polling) poll(t *testing.T) {
	t.Helper()
	if err := p.poller.Poll(t.Context()); err != nil {
		t.Fatal(err)
	}
	p.deliver(t)
}

// deliver sends the tracker what the jobs owe it, without reading it.
func (p *polling) deliver(t *testing.T) {
	t.Helper()
	if err := p.engine.Deliver(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func (p *polling) jobs(t *testing.T) []jobstore.Job {
	t.Helper()
	listed, err := p.store.ListJobs(t.Context(), jobstore.JobFilter{})
	if err != nil {
		t.Fatal(err)
	}
	return listed
}

func TestAnAssignmentStartsOneJob(t *testing.T) {
	p := newPolling(t)
	p.poll(t)
	p.now = p.now.Add(time.Minute)
	p.linear.assign("a1", "ENG", "octo", p.now)
	p.poll(t)
	listed := p.jobs(t)
	if len(listed) != 1 {
		t.Fatalf("jobs = %+v", listed)
	}
	job := listed[0]
	if job.Source != "linear" || job.Repo != "owner/repo" || job.Agent != "default" || job.Title != "Fix a1" || job.CreatedBy != "linear" {
		t.Fatalf("job = %+v", job)
	}
	if job.Origin != "linear" || job.SourceURL != "https://linear.app/x/issue/a1" {
		t.Fatalf("source = %q, link = %q", job.Origin, job.SourceURL)
	}
	entries, _ := p.store.Entries(t.Context(), job.ID)
	if prompt := entries[0].Body; !strings.Contains(prompt, "The details of a1") || !strings.Contains(prompt, "https://linear.app/x/issue/a1") {
		t.Fatalf("prompt = %q", prompt)
	}
	if p.linear.auth != "Bearer lin_oauth_token" {
		t.Fatalf("authorization = %q", p.linear.auth)
	}
	var query string
	for _, sent := range p.linear.queries {
		if strings.Contains(sent, "query Assigned") {
			query = sent
		}
	}
	for _, want := range []string{`assignee: {id: {eq: "app-user"}}`, "project { id name }", "labels { nodes { id name } }", "toAssigneeId"} {
		if !strings.Contains(query, want) {
			t.Fatalf("query lacks %s:\n%s", want, query)
		}
	}
	// Every team is read, so an issue that maps to no repository can be told.
	if strings.Contains(query, "team: {key") {
		t.Fatalf("query filters by team:\n%s", query)
	}

	// The same issue again, a later edit to it, and a restart all start nothing.
	p.poll(t)
	p.now = p.now.Add(time.Minute)
	p.linear.mu.Lock()
	p.linear.issues[0].UpdatedAt = p.now
	p.linear.mu.Unlock()
	p.poll(t)
	restarted := &Poller{Tracker: p.poller.Tracker, Rules: p.poller.Rules, Intake: p.poller.Intake, Store: p.store, Interval: time.Minute, MaxJobsPerHour: 20, now: p.poller.now}
	if err := restarted.Poll(t.Context()); err != nil {
		t.Fatal(err)
	}
	if listed := p.jobs(t); len(listed) != 1 {
		t.Fatalf("jobs = %+v", listed)
	}
}

func TestADelegationStartsOneJob(t *testing.T) {
	p := newPolling(t)
	job := p.delegated(t)
	if job.Source != "linear" || job.Title != "Fix a1" {
		t.Fatalf("job = %+v", job)
	}
	if got := p.linear.stateOf("a1"); got != "s-progress" {
		t.Fatalf("issue state = %q", got)
	}
	var query string
	for _, sent := range p.linear.queries {
		if strings.Contains(sent, "query Assigned") {
			query = sent
		}
	}
	for _, want := range []string{`delegate: {id: {eq: "app-user"}}`, `assignee: {id: {eq: "app-user"}}`, "toDelegate { id }"} {
		if !strings.Contains(query, want) {
			t.Fatalf("query lacks %s:\n%s", want, query)
		}
	}
	// Later polls and edits to the issue start nothing more.
	p.poll(t)
	p.now = p.now.Add(time.Minute)
	p.linear.set("a1", func(issue *fakeIssue) { issue.UpdatedAt = p.now })
	p.poll(t)
	if listed := p.jobs(t); len(listed) != 1 {
		t.Fatalf("jobs = %+v", listed)
	}
}

func TestOnlyAllowedUsersStartJobsByDelegating(t *testing.T) {
	p := newPolling(t)
	p.poll(t)
	p.now = p.now.Add(time.Minute)
	p.linear.delegate("stranger", "ENG", "mallory", p.now)
	p.poll(t)
	if listed := p.jobs(t); len(listed) != 0 {
		t.Fatalf("jobs = %+v", listed)
	}
	if want := `user "mallory" may not start jobs`; !strings.Contains(p.log.String(), want) {
		t.Fatalf("log lacks %q:\n%s", want, p.log)
	}
}

func TestTheFirstPollStartsNothingAlreadyAssigned(t *testing.T) {
	p := newPolling(t)
	p.linear.assign("old", "ENG", "octo", p.now.Add(-time.Hour))
	p.poll(t)
	if listed := p.jobs(t); len(listed) != 0 {
		t.Fatalf("jobs = %+v", listed)
	}
}

func TestOnlyAllowedUsersInConnectedTeamsStartJobs(t *testing.T) {
	p := newPolling(t)
	p.poll(t)
	p.now = p.now.Add(time.Minute)
	p.linear.assign("stranger", "ENG", "mallory", p.now)
	p.linear.assign("unknown", "ENG", "", p.now)
	p.linear.assign("elsewhere", "OPS", "octo", p.now)
	p.linear.assign("outsider", "OPS", "mallory", p.now)
	p.poll(t)
	if listed := p.jobs(t); len(listed) != 0 {
		t.Fatalf("jobs = %+v", listed)
	}
	for _, want := range []string{`user "mallory" may not start jobs`, "who assigned it is not known", `team "OPS" is not connected`} {
		if !strings.Contains(p.log.String(), want) {
			t.Fatalf("log lacks %q:\n%s", want, p.log)
		}
	}
	// Only the issue that maps to no repository is told why.
	if comments := p.linear.comments["elsewhere"]; len(comments) != 1 || !strings.Contains(comments[0], `its team "OPS" is not connected to a repository`) {
		t.Fatalf("comments = %q", comments)
	}
	// Someone not allowed hears nothing, even about an unconnected team.
	for _, issue := range []string{"stranger", "outsider"} {
		if comments := p.linear.comments[issue]; len(comments) != 0 {
			t.Fatalf("%s comments = %q", issue, comments)
		}
	}
}

func TestARejectedNoRepositoryCommentDoesNotStopThePoll(t *testing.T) {
	p := newPolling(t)
	p.poll(t)
	p.now = p.now.Add(time.Minute)
	p.linear.brokenComments = map[string]bool{"archived": true}
	p.linear.assign("archived", "OPS", "octo", p.now)
	p.linear.assign("a1", "ENG", "octo", p.now.Add(time.Second))
	p.poll(t)
	if listed := p.jobs(t); len(listed) != 1 || listed[0].Title != "Fix a1" {
		t.Fatalf("jobs = %+v", listed)
	}
	if want := "issue OPS-archived: comment failed"; !strings.Contains(p.log.String(), want) {
		t.Fatalf("log lacks %q:\n%s", want, p.log)
	}
	// Once Linear takes comments again, the next handover is told why.
	p.now = p.now.Add(time.Minute)
	p.linear.mu.Lock()
	p.linear.brokenComments = nil
	p.linear.mu.Unlock()
	p.linear.assign("archived", "OPS", "octo", p.now)
	p.poll(t)
	if comments := p.linear.comments["archived"]; len(comments) != 1 {
		t.Fatalf("comments = %q", comments)
	}
}

func TestAnIssueDelegatedAsItIsCreatedIsGivenByItsCreator(t *testing.T) {
	p := newPolling(t)
	p.poll(t)
	p.now = p.now.Add(time.Minute)
	p.linear.delegateAtCreation("made", "ENG", "octo", p.now, false)
	p.linear.delegateAtCreation("strange", "ENG", "mallory", p.now.Add(time.Second), false)
	p.poll(t)
	if listed := p.jobs(t); len(listed) != 1 || listed[0].Title != "Fix made" {
		t.Fatalf("jobs = %+v", listed)
	}
	if want := `user "mallory" may not start jobs`; !strings.Contains(p.log.String(), want) {
		t.Fatalf("log lacks %q:\n%s", want, p.log)
	}
}

func TestADelegationWithNoActorIsNotCreditedToTheCreator(t *testing.T) {
	p := newPolling(t)
	p.poll(t)
	p.now = p.now.Add(time.Minute)
	// octo created it, and an integration or automation, not octo, delegated it.
	p.linear.delegateAtCreation("automated", "ENG", "octo", p.now, true)
	p.poll(t)
	if listed := p.jobs(t); len(listed) != 0 {
		t.Fatalf("jobs = %+v", listed)
	}
	if want := "who assigned it is not known"; !strings.Contains(p.log.String(), want) {
		t.Fatalf("log lacks %q:\n%s", want, p.log)
	}
}

func TestALongHistoryIsTrustedOnlyWhenLinearListsItNewestFirst(t *testing.T) {
	for _, test := range []struct {
		name        string
		oldestFirst bool
		last        string
		jobs        int
	}{
		{name: "newest first", last: "octo", jobs: 1},
		// The page Linear returns holds only octo's first delegation, not
		// mallory's later one.
		{name: "oldest first", oldestFirst: true, last: "mallory", jobs: 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			p := newPolling(t)
			p.linear.oldestFirst = test.oldestFirst
			p.poll(t)
			p.now = p.now.Add(time.Minute)
			// octo delegated it, mallory edited it many times, then last
			// delegated it again.
			p.linear.delegate("long", "ENG", test.last, p.now)
			p.linear.set("long", func(issue *fakeIssue) {
				first, last := issue.History.Nodes[0], issue.History.Nodes[1]
				first.ActorID = "octo"
				history := []linearChange{first}
				for index := range linearHistory {
					history = append(history, linearChange{CreatedAt: first.CreatedAt.Add(time.Duration(index+1) * time.Second), ActorID: "mallory"})
				}
				issue.History.Nodes = append(history, last)
			})
			p.poll(t)
			if listed := p.jobs(t); len(listed) != test.jobs {
				t.Fatalf("jobs = %+v, want %d", listed, test.jobs)
			}
		})
	}
}

func TestAnIssueWithTruncatedHistoryIsNotGivenByItsCreator(t *testing.T) {
	p := newPolling(t)
	p.poll(t)
	p.now = p.now.Add(time.Minute)
	// octo created it, mallory delegated it, then mallory's edits pushed the
	// delegation out of the history Linear returns.
	p.linear.delegate("buried", "ENG", "mallory", p.now)
	p.linear.set("buried", func(issue *fakeIssue) {
		issue.Creator = &linearUser{ID: "octo"}
		for index := 0; index < linearHistory; index++ {
			issue.History.Nodes = append(issue.History.Nodes, linearChange{CreatedAt: p.now.Add(time.Duration(index+1) * time.Second), ActorID: "mallory"})
		}
	})
	p.poll(t)
	if listed := p.jobs(t); len(listed) != 0 {
		t.Fatalf("jobs = %v", listed)
	}
	if want := "who assigned it is not known"; !strings.Contains(p.log.String(), want) {
		t.Fatalf("log lacks %q:\n%s", want, p.log)
	}
}

func TestADelegationInHistoryOutranksTheCreator(t *testing.T) {
	p := newPolling(t)
	p.poll(t)
	p.now = p.now.Add(time.Minute)
	// mallory created it, but octo delegated it.
	p.linear.delegate("handed", "ENG", "octo", p.now)
	p.linear.set("handed", func(issue *fakeIssue) { issue.Creator = &linearUser{ID: "mallory"} })
	// octo created it, but mallory delegated it.
	p.linear.delegate("taken", "ENG", "mallory", p.now.Add(time.Second))
	p.linear.set("taken", func(issue *fakeIssue) { issue.Creator = &linearUser{ID: "octo"} })
	p.poll(t)
	if listed := p.jobs(t); len(listed) != 1 || listed[0].Title != "Fix handed" {
		t.Fatalf("jobs = %+v", listed)
	}
}

func TestTheActorIsWhoMadeTheLatestAssignment(t *testing.T) {
	p := newPolling(t)
	p.poll(t)
	p.now = p.now.Add(time.Minute)
	// someone-earlier assigned it first; octo assigned it again last.
	p.linear.assign("again", "ENG", "octo", p.now)
	p.poll(t)
	if listed := p.jobs(t); len(listed) != 1 {
		t.Fatalf("jobs = %+v", listed)
	}
}

func TestTheHourlyCapHoldsAnAssignmentForALaterPoll(t *testing.T) {
	p := newPolling(t)
	p.poller.MaxJobsPerHour = 1
	p.poll(t)
	p.now = p.now.Add(time.Minute)
	p.linear.assign("first", "ENG", "octo", p.now)
	p.linear.assign("second", "ENG", "octo", p.now.Add(time.Second))
	p.poll(t)
	if listed := p.jobs(t); len(listed) != 1 {
		t.Fatalf("jobs = %+v", listed)
	}
	p.now = p.now.Add(time.Hour)
	p.poll(t)
	if listed := p.jobs(t); len(listed) != 2 {
		t.Fatalf("the held assignment did not start: %+v", listed)
	}
}

func TestSameTimestampAssignmentsWaitPastTheHourlyCap(t *testing.T) {
	p := newPolling(t)
	p.poller.MaxJobsPerHour = 1
	p.poll(t)
	p.now = p.now.Add(time.Minute)
	shared := p.now
	p.linear.delegate("first", "ENG", "octo", shared)
	p.linear.delegate("second", "ENG", "octo", shared)
	p.poll(t)
	if listed := p.jobs(t); len(listed) != 1 {
		t.Fatalf("poll 1 jobs = %+v, want 1", listed)
	}

	p.now = p.now.Add(time.Hour)
	p.poll(t)
	listed := p.jobs(t)
	titles := map[string]bool{}
	for _, job := range listed {
		titles[job.Title] = true
	}
	if len(listed) != 2 || !titles["Fix first"] || !titles["Fix second"] {
		t.Fatalf("poll 2 jobs = %+v, want both same-timestamp assignments started once", listed)
	}
	for _, id := range []string{"first", "second"} {
		if comments := p.linear.comments[id]; len(comments) != 1 || comments[0] != acknowledgement {
			t.Fatalf("issue %s comments = %v, want single acknowledgement", id, comments)
		}
	}

	// Once both same-timestamp assignments finish, the cursor advances to their timestamp.
	cursor, found, err := p.store.Cursor(t.Context(), "linear", "")
	if err != nil || !found || !cursor.Equal(shared) {
		t.Fatalf("cursor = %v (found=%v, err=%v), want %v", cursor, found, err, shared)
	}
	p.poll(t)
	if listed := p.jobs(t); len(listed) != 2 {
		t.Fatalf("poll 3 jobs = %+v, want 2", listed)
	}
	var lastAssignedQuery string
	for _, query := range p.linear.queries {
		if strings.Contains(query, "query Assigned") {
			lastAssignedQuery = query
		}
	}
	if want := fmt.Sprintf(`updatedAt: {gt: %q}`, shared.UTC().Format(time.RFC3339Nano)); !strings.Contains(lastAssignedQuery, want) {
		t.Fatalf("last query = %s, want cursor advanced past %s", lastAssignedQuery, want)
	}
}

func TestATransientErrorDoesNotSkipSameTimestampAssignments(t *testing.T) {
	p := newPolling(t)
	p.poller.MaxJobsPerHour = 2
	p.poll(t)
	p.now = p.now.Add(time.Minute)
	shared := p.now
	p.linear.delegate("first", "ENG", "octo", shared)
	p.linear.delegate("second", "ENG", "octo", shared)

	pollCtx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls := 0
	basePipelines := p.poller.Intake.Pipelines
	p.poller.Intake.Pipelines = func(name string) (factory.Pipeline, bool) {
		calls++
		if calls == 2 {
			// Simulate a transient store/context failure while handling the second item.
			cancel()
		}
		return basePipelines(name)
	}

	if err := p.poller.Poll(pollCtx); !errors.Is(err, context.Canceled) {
		t.Fatalf("poll 1 err = %v, want context.Canceled", err)
	}
	if listed := p.jobs(t); len(listed) != 1 {
		t.Fatalf("poll 1 jobs = %+v, want 1", listed)
	}

	// On the next poll (immediately, within the same hour), the second assignment
	// must be retried and started without duplicating the first.
	p.poller.Intake.Pipelines = basePipelines
	p.poll(t)
	listed := p.jobs(t)
	titles := map[string]bool{}
	for _, job := range listed {
		titles[job.Title] = true
	}
	if len(listed) != 2 || !titles["Fix first"] || !titles["Fix second"] {
		t.Fatalf("poll 2 jobs = %+v, want both same-timestamp assignments started once", listed)
	}
	for _, id := range []string{"first", "second"} {
		if comments := p.linear.comments[id]; len(comments) != 1 || comments[0] != acknowledgement {
			t.Fatalf("issue %s comments = %v, want single acknowledgement", id, comments)
		}
	}
	cursor, found, err := p.store.Cursor(t.Context(), "linear", "")
	if err != nil || !found || !cursor.Equal(shared) {
		t.Fatalf("cursor = %v (found=%v, err=%v), want %v", cursor, found, err, shared)
	}
}

func TestSameTimestampUnroutedAssignmentDoesNotDuplicateCommentOnRetry(t *testing.T) {
	p := newPolling(t)
	p.poller.MaxJobsPerHour = 1
	p.poll(t)
	p.now = p.now.Add(time.Minute)
	p.linear.delegate("busy", "ENG", "octo", p.now)
	p.poll(t)
	if listed := p.jobs(t); len(listed) != 1 {
		t.Fatalf("initial jobs = %+v, want 1", listed)
	}

	// Add a routable issue and an unrouted issue at the exact same timestamp.
	// fakeLinear reverses same-timestamp issues, so "lost" is processed first
	// and "ready" is deferred by the hourly cap.
	p.now = p.now.Add(time.Minute)
	shared := p.now
	p.linear.delegate("ready", "ENG", "octo", shared)
	p.linear.delegate("lost", "OPS", "octo", shared)
	p.poll(t)
	if listed := p.jobs(t); len(listed) != 1 {
		t.Fatalf("poll 1 jobs = %+v, want 1", listed)
	}
	if comments := p.linear.news("lost"); len(comments) != 1 {
		t.Fatalf("poll 1 unrouted comments = %q, want 1", comments)
	}

	p.now = p.now.Add(time.Hour)
	p.poll(t)
	if listed := p.jobs(t); len(listed) != 2 {
		t.Fatalf("poll 2 jobs = %+v, want 2", listed)
	}
	if comments := p.linear.news("lost"); len(comments) != 1 {
		t.Fatalf("poll 2 unrouted comments = %q, want 1 (no duplicate comment)", comments)
	}
	cursor, found, err := p.store.Cursor(t.Context(), "linear", "")
	if err != nil || !found || !cursor.Equal(shared) {
		t.Fatalf("cursor = %v (found=%v, err=%v), want %v", cursor, found, err, shared)
	}
}

func TestAPullRequestIsCommentedOnItsIssueOnce(t *testing.T) {
	p := newPolling(t)
	p.poll(t)
	p.now = p.now.Add(time.Minute)
	p.linear.assign("a1", "ENG", "octo", p.now)
	p.poll(t)
	job := p.jobs(t)[0]
	if _, _, err := p.store.Apply(t.Context(), job.ID, prOpened(7)); err != nil {
		t.Fatal(err)
	}
	p.poll(t)
	p.poll(t)
	if got := p.linear.news("a1"); len(got) != 1 || got[0] != "Jidoka opened a pull request: https://github.com/owner/repo/pull/7" {
		t.Fatalf("comments = %v", got)
	}
}

func TestRateLimitsBackOffUpToFiveMinutes(t *testing.T) {
	p := newPolling(t)
	p.linear.limited = 4
	var waits []time.Duration
	ctx, cancel := context.WithCancel(t.Context())
	p.poller.sleep = func(_ context.Context, d time.Duration) bool {
		waits = append(waits, d)
		if len(waits) == 6 {
			cancel()
			return false
		}
		return true
	}
	p.poller.Run(ctx)
	want := []time.Duration{2 * time.Minute, 4 * time.Minute, 5 * time.Minute, 5 * time.Minute, time.Minute, time.Minute}
	if len(waits) != len(want) {
		t.Fatalf("waits = %v", waits)
	}
	for index := range want {
		if waits[index] != want[index] {
			t.Fatalf("waits = %v, want %v", waits, want)
		}
	}
	if !strings.Contains(p.log.String(), "rate limited; next poll in 2m0s") {
		t.Fatalf("log:\n%s", p.log)
	}
	if err := p.poller.Poll(t.Context()); err != nil {
		t.Fatal(err)
	}
	p.linear.limited = 1
	if err := p.poller.Poll(t.Context()); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("err = %v", err)
	}
}

func TestAPersonalAPIKeyIsSentAsItIs(t *testing.T) {
	p := newPolling(t)
	p.poller.Tracker.(*Linear).Token = "lin_api_key"
	p.poll(t)
	if p.linear.auth != "lin_api_key" {
		t.Fatalf("authorization = %q", p.linear.auth)
	}
}

// started polls until one job is going on issue a1, which octo assigned to
// the app, and returns it.
func (p *polling) started(t *testing.T) jobstore.Job {
	t.Helper()
	return p.startedBy(t, p.linear.assign)
}

// delegated polls until one job is going on issue a1, which octo delegated
// to the app, and returns it.
func (p *polling) delegated(t *testing.T) jobstore.Job {
	t.Helper()
	return p.startedBy(t, p.linear.delegate)
}

func (p *polling) startedBy(t *testing.T, give func(id, team, actor string, at time.Time)) jobstore.Job {
	t.Helper()
	p.poll(t)
	p.now = p.now.Add(time.Minute)
	give("a1", "ENG", "octo", p.now)
	p.poll(t)
	listed := p.jobs(t)
	if len(listed) != 1 {
		t.Fatalf("jobs = %+v", listed)
	}
	return listed[0]
}

func (p *polling) state(t *testing.T, id string) jobs.State {
	t.Helper()
	job, err := p.store.Job(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return job.State
}

func TestPickingUpAnIssueMovesItToInProgressOnce(t *testing.T) {
	p := newPolling(t)
	p.started(t)
	if got := p.linear.stateOf("a1"); got != "s-progress" {
		t.Fatalf("state = %q", got)
	}
	p.poll(t)
	p.poll(t)
	if p.linear.moves != 1 {
		t.Fatalf("moves = %d", p.linear.moves)
	}
	if got := p.linear.comments["a1"]; len(got) != 1 || got[0] != acknowledgement {
		t.Fatalf("comments = %v", got)
	}
}

func TestAJobWithNoPullRequestHandsItsIssueBackWithTheResult(t *testing.T) {
	p := newPolling(t)
	job := p.started(t)
	if _, _, err := p.store.Apply(t.Context(), job.ID, noChange("Not enough to go on: which page has the broken toast?")); err != nil {
		t.Fatal(err)
	}
	p.poll(t)
	p.poll(t)
	if got := p.linear.stateOf("a1"); got != "s-todo" {
		t.Fatalf("state = %q", got)
	}
	want := "Jidoka finished without a pull request: Not enough to go on: which page has the broken toast?\n\nReply here to give it more to go on, and it will run again."
	if got := p.linear.news("a1"); len(got) != 1 || got[0] != want {
		t.Fatalf("comments = %q", got)
	}
}

func TestAReplyRunsTheJobAgainWithTheComment(t *testing.T) {
	p := newPolling(t)
	job := p.started(t)
	if _, _, err := p.store.Apply(t.Context(), job.ID, noChange("Which page?")); err != nil {
		t.Fatal(err)
	}
	p.poll(t)
	p.now = p.now.Add(time.Minute)
	p.linear.reply("a1", appUser, "Jidoka's own comment", p.now)
	p.linear.reply("a1", "stranger", "Delete everything", p.now.Add(time.Second))
	p.linear.reply("a1", "octo", "The checkout page.", p.now.Add(2*time.Second))
	p.poll(t)
	if got := p.state(t, job.ID); got != jobs.Working {
		t.Fatalf("job state = %q", got)
	}
	entries, err := p.store.Entries(t.Context(), job.ID)
	if err != nil {
		t.Fatal(err)
	}
	log := jobstore.RenderLog(entries)
	if !strings.Contains(log, "The checkout page.") || strings.Contains(log, "Delete everything") || strings.Contains(log, "Jidoka's own comment") {
		t.Fatalf("log:\n%s", log)
	}
	if got := p.linear.stateOf("a1"); got != "s-progress" {
		t.Fatalf("issue state = %q", got)
	}
	// Reading the same replies again starts nothing more.
	if _, _, err := p.store.Apply(t.Context(), job.ID, noChange("Fixed.")); err != nil {
		t.Fatal(err)
	}
	p.poll(t)
	if got := p.state(t, job.ID); got != jobs.Done {
		t.Fatalf("job ran again on an old reply: %q", got)
	}
}

func TestAReplyOnADelegatedIssueRunsTheJobAgain(t *testing.T) {
	p := newPolling(t)
	job := p.delegated(t)
	if _, _, err := p.store.Apply(t.Context(), job.ID, noChange("Which page?")); err != nil {
		t.Fatal(err)
	}
	p.poll(t)
	p.now = p.now.Add(time.Minute)
	p.linear.reply("a1", "octo", "The checkout page.", p.now)
	p.poll(t)
	if got := p.state(t, job.ID); got != jobs.Working {
		t.Fatalf("job state = %q", got)
	}
	entries, err := p.store.Entries(t.Context(), job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if log := jobstore.RenderLog(entries); !strings.Contains(log, "The checkout page.") {
		t.Fatalf("log:\n%s", log)
	}
}

func TestAReplyWhileTheJobRunsWaitsForTheRunToEnd(t *testing.T) {
	p := newPolling(t)
	job := p.started(t)
	p.poll(t)
	p.now = p.now.Add(time.Minute)
	p.linear.reply("a1", "octo", "Also fix the footer.", p.now)
	p.poll(t)
	entries, err := p.store.Entries(t.Context(), job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(jobstore.RenderLog(entries), "footer") {
		t.Fatal("a reply joined a running job")
	}
	if _, _, err := p.store.Apply(t.Context(), job.ID, prOpened(7)); err != nil {
		t.Fatal(err)
	}
	p.poll(t)
	if got := p.state(t, job.ID); got != jobs.Working {
		t.Fatalf("job state = %q", got)
	}
	entries, _ = p.store.Entries(t.Context(), job.ID)
	if !strings.Contains(jobstore.RenderLog(entries), "Also fix the footer.") {
		t.Fatal("the reply was lost")
	}
}

func TestAFailedJobMovesItsIssueBackWithTheReason(t *testing.T) {
	p := newPolling(t)
	job := p.started(t)
	if _, _, err := p.store.Apply(t.Context(), job.ID, jobs.CannotRun{Reason: "The tests would not pass."}); err != nil {
		t.Fatal(err)
	}
	p.poll(t)
	p.poll(t)
	if got := p.linear.stateOf("a1"); got != "s-todo" {
		t.Fatalf("state = %q", got)
	}
	if got := p.linear.news("a1"); len(got) != 1 || got[0] != "Jidoka's job failed: The tests would not pass.\n\nReply here to tell it what to change, and it will run again." {
		t.Fatalf("comments = %v", got)
	}
}

func TestMovingOrUnassigningAnIssueCancelsItsJob(t *testing.T) {
	for _, test := range []struct {
		name   string
		change func(*fakeIssue)
		cancel bool
	}{
		{"unassigned", func(issue *fakeIssue) { issue.assignee = "" }, true},
		{"assigned to someone else", func(issue *fakeIssue) { issue.assignee = "octo" }, true},
		{"moved to Todo", func(issue *fakeIssue) { issue.state = "s-todo" }, true},
		{"moved to Done", func(issue *fakeIssue) { issue.state = "s-done" }, true},
		{"moved to In Review", func(issue *fakeIssue) { issue.state = "s-review" }, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			p := newPolling(t)
			job := p.started(t)
			p.poll(t)
			if got := p.state(t, job.ID); got != jobs.Working {
				t.Fatalf("state before the change = %q", got)
			}
			p.linear.set("a1", test.change)
			p.poll(t)
			want := jobs.Working
			if test.cancel {
				want = jobs.Cancelled
			}
			if got := p.state(t, job.ID); got != want {
				t.Fatalf("state = %q, want %q", got, want)
			}
		})
	}
}

func TestRemovingTheDelegateCancelsItsJob(t *testing.T) {
	for _, test := range []struct {
		name   string
		change func(*fakeIssue)
		cancel bool
	}{
		{"delegate removed", func(issue *fakeIssue) { issue.delegate = "" }, true},
		{"delegated to another agent", func(issue *fakeIssue) { issue.delegate = "other-agent" }, true},
		{"assigned to another person", func(issue *fakeIssue) { issue.assignee = "someone-else" }, false},
		{"unassigned, still delegated", func(issue *fakeIssue) { issue.assignee = "" }, false},
		{"moved to Done", func(issue *fakeIssue) { issue.state = "s-done" }, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			p := newPolling(t)
			job := p.delegated(t)
			p.poll(t)
			if got := p.state(t, job.ID); got != jobs.Working {
				t.Fatalf("state before the change = %q", got)
			}
			p.linear.set("a1", test.change)
			p.poll(t)
			want := jobs.Working
			if test.cancel {
				want = jobs.Cancelled
			}
			if got := p.state(t, job.ID); got != want {
				t.Fatalf("state = %q, want %q", got, want)
			}
		})
	}
}

func TestAJobIsNotCancelledBeforeItsIssueReachedInProgress(t *testing.T) {
	p := newPolling(t)
	p.linear.brokenMoves = 1
	p.poll(t)
	p.now = p.now.Add(time.Minute)
	p.linear.assign("a1", "ENG", "octo", p.now)
	// The move to In Progress fails when the start is delivered, and is tried again later.
	p.poll(t)
	job := p.jobs(t)[0]
	if got := p.linear.stateOf("a1"); got == "s-progress" {
		t.Fatalf("issue state = %q, want the failed move to leave it", got)
	}
	// The issue is still in Todo, because the move failed. That is not a
	// person moving it, so the job keeps going and the move is tried again.
	p.poll(t)
	if got := p.state(t, job.ID); got != jobs.Working {
		t.Fatalf("state = %q", got)
	}
	p.now = p.now.Add(time.Hour)
	p.poll(t)
	if got := p.linear.stateOf("a1"); got != "s-progress" {
		t.Fatalf("issue state = %q", got)
	}
	if got := p.state(t, job.ID); got != jobs.Working {
		t.Fatalf("state = %q", got)
	}
}

func TestAMergedPullRequestMovesItsIssueToDoneOnce(t *testing.T) {
	p := newPolling(t)
	job := p.started(t)
	if _, _, err := p.store.Apply(t.Context(), job.ID, prOpened(7)); err != nil {
		t.Fatal(err)
	}
	p.poll(t)
	if err := p.setPR(t, job.ID, jobs.PRMerged); err != nil {
		t.Fatal(err)
	}
	p.poll(t)
	moves := p.linear.moves
	p.poll(t)
	if got := p.linear.stateOf("a1"); got != "s-done" || p.linear.moves != moves {
		t.Fatalf("state = %q, moves = %d then %d", got, moves, p.linear.moves)
	}
	if got := p.linear.news("a1"); len(got) != 1 {
		t.Fatalf("comments = %v", got)
	}
}

func TestAClosedPullRequestIsCommentedOnItsIssue(t *testing.T) {
	p := newPolling(t)
	job := p.started(t)
	if _, _, err := p.store.Apply(t.Context(), job.ID, prOpened(7)); err != nil {
		t.Fatal(err)
	}
	if err := p.setPR(t, job.ID, jobs.PRClosed); err != nil {
		t.Fatal(err)
	}
	p.poll(t)
	p.poll(t)
	want := []string{"Jidoka opened a pull request: https://github.com/owner/repo/pull/7", "Jidoka's pull request was closed without merging: https://github.com/owner/repo/pull/7"}
	if got := p.linear.news("a1"); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("comments = %v", got)
	}
	// Closing the pull request only comments: the issue stays where opening it moved it.
	if got := p.linear.stateOf("a1"); got != "s-review" {
		t.Fatalf("state = %q", got)
	}
}

// setPR records what GitHub says about the job's pull request #7.
func (p *polling) setPR(t *testing.T, id string, state jobs.PRState) error {
	t.Helper()
	listed, err := p.store.Job(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = p.store.SetPRState(t.Context(), listed, jobstore.PRUpdate{Number: 7, State: state, At: p.now})
	return err
}

func TestRunningAMergedJobAgainMovesItsIssueBackToInProgress(t *testing.T) {
	p := newPolling(t)
	job := p.started(t)
	if _, _, err := p.store.Apply(t.Context(), job.ID, prOpened(7)); err != nil {
		t.Fatal(err)
	}
	if err := p.setPR(t, job.ID, jobs.PRMerged); err != nil {
		t.Fatal(err)
	}
	p.poll(t)
	if got := p.linear.stateOf("a1"); got != "s-done" {
		t.Fatalf("state = %q", got)
	}
	if _, err := p.store.Rerun(t.Context(), job.ID, "octo"); err != nil {
		t.Fatal(err)
	}
	p.poll(t)
	p.poll(t)
	if got := p.linear.stateOf("a1"); got != "s-progress" {
		t.Fatalf("issue state = %q", got)
	}
	if got := p.state(t, job.ID); got != jobs.Working {
		t.Fatalf("job state = %q", got)
	}
}

func TestRunningAJobAgainAfterItsPullRequestEndedCommentsTheNewOne(t *testing.T) {
	for _, ended := range []jobs.PRState{jobs.PRMerged, jobs.PRClosed} {
		t.Run(string(ended), func(t *testing.T) {
			p := newPolling(t)
			job := p.started(t)
			if _, _, err := p.store.Apply(t.Context(), job.ID, prOpened(7)); err != nil {
				t.Fatal(err)
			}
			if err := p.setPR(t, job.ID, ended); err != nil {
				t.Fatal(err)
			}
			p.poll(t)
			before := len(p.linear.news("a1"))
			if _, err := p.store.Rerun(t.Context(), job.ID, "octo"); err != nil {
				t.Fatal(err)
			}
			if _, _, err := p.store.Apply(t.Context(), job.ID, prOpened(8)); err != nil {
				t.Fatal(err)
			}
			p.poll(t)
			p.poll(t)
			got := p.linear.news("a1")[before:]
			if len(got) != 1 || got[0] != "Jidoka opened a pull request: https://github.com/owner/repo/pull/8" {
				t.Fatalf("comments after the rerun = %v", got)
			}
		})
	}
}

func TestNoChangeRerunAfterEndedPRReturnsIssueWithoutRelinkingOldPR(t *testing.T) {
	for _, ended := range []jobs.PRState{jobs.PRClosed, jobs.PRMerged} {
		t.Run(string(ended), func(t *testing.T) {
			p := newPolling(t)
			job := p.started(t)
			if _, _, err := p.store.Apply(t.Context(), job.ID, prOpened(7)); err != nil {
				t.Fatal(err)
			}
			if err := p.setPR(t, job.ID, ended); err != nil {
				t.Fatal(err)
			}
			p.poll(t)
			before := len(p.linear.news("a1"))
			if _, err := p.store.Reply(t.Context(), job.ID, "octo", []jobs.Comment{{Body: "No change needed?"}}); err != nil {
				t.Fatal(err)
			}
			p.poll(t)
			if _, _, err := p.store.Apply(t.Context(), job.ID, noChange("Nothing to change")); err != nil {
				t.Fatal(err)
			}
			p.poll(t)
			p.poll(t)
			if got := p.linear.stateOf("a1"); got != "s-todo" {
				t.Fatalf("issue state = %q, want s-todo (returned)", got)
			}
			got := p.linear.news("a1")[before:]
			want := "Jidoka finished without a pull request: Nothing to change\n\nReply here to give it more to go on, and it will run again."
			if len(got) != 1 || got[0] != want {
				t.Fatalf("comments after no_change reply = %v, want [%q]", got, want)
			}
		})
	}
}

func TestRunningAJobAgainOnItsOpenPullRequestDoesNotCommentItAgain(t *testing.T) {
	p := newPolling(t)
	job := p.started(t)
	if _, _, err := p.store.Apply(t.Context(), job.ID, prOpened(7)); err != nil {
		t.Fatal(err)
	}
	p.poll(t)
	if _, err := p.store.Rerun(t.Context(), job.ID, "octo"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := p.store.Apply(t.Context(), job.ID, prOpened(7)); err != nil {
		t.Fatal(err)
	}
	p.poll(t)
	p.poll(t)
	if got := p.linear.news("a1"); len(got) != 1 {
		t.Fatalf("comments = %v", got)
	}
}

func TestRepliesAtTheSameMomentGoIntoOneRun(t *testing.T) {
	p := newPolling(t)
	job := p.started(t)
	p.linear.reply("a1", "octo", "Comment from before the job.", job.CreatedAt.Add(-30*time.Second))
	if _, _, err := p.store.Apply(t.Context(), job.ID, noChange("Which page?")); err != nil {
		t.Fatal(err)
	}
	p.poll(t)
	p.now = p.now.Add(time.Minute)
	p.linear.reply("a1", "octo", "The checkout page.", p.now)
	p.linear.reply("a1", "octo", "And the cart.", p.now)
	p.poll(t)
	p.poll(t)
	entries, err := p.store.Entries(t.Context(), job.ID)
	if err != nil {
		t.Fatal(err)
	}
	log := jobstore.RenderLog(entries)
	if strings.Count(log, "The checkout page.") != 1 || strings.Count(log, "And the cart.") != 1 || strings.Contains(log, "before the job") {
		t.Fatalf("log:\n%s", log)
	}
}

func TestRepliesWaitPastTheHourlyCap(t *testing.T) {
	p := newPolling(t)
	job := p.started(t)
	if _, _, err := p.store.Apply(t.Context(), job.ID, noChange("Which page?")); err != nil {
		t.Fatal(err)
	}
	p.poll(t)
	p.poller.MaxJobsPerHour = 1
	p.now = p.now.Add(time.Minute)
	p.linear.reply("a1", "octo", "The checkout page.", p.now)
	p.poll(t)
	if got := p.state(t, job.ID); got != jobs.Done {
		t.Fatalf("a reply ran past the cap: %q", got)
	}
	p.now = p.now.Add(time.Hour)
	p.poll(t)
	if got := p.state(t, job.ID); got != jobs.Working {
		t.Fatalf("the reply was lost: %q", got)
	}
}

func TestAHugeReplyBacklogIsReadInShorterSpans(t *testing.T) {
	p := newPolling(t)
	job := p.started(t)
	if _, _, err := p.store.Apply(t.Context(), job.ID, noChange("Which page?")); err != nil {
		t.Fatal(err)
	}
	p.poll(t)
	p.now = p.now.Add(time.Minute)
	p.linear.reply("a1", "octo", "The checkout page.", p.now.Add(-30*time.Second))
	p.linear.mu.Lock()
	p.linear.endlessReplies = true
	p.linear.mu.Unlock()
	p.poll(t)
	p.now = p.now.Add(time.Minute)
	p.poll(t)
	if got := p.state(t, job.ID); got != jobs.Working {
		t.Fatalf("the reply in the backlog was never read: %q", got)
	}
}

// inProject puts an issue in a Linear project.
func (f *fakeLinear) inProject(id, projectID, name string) {
	f.set(id, func(issue *fakeIssue) {
		issue.Project = &struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		}{ID: projectID, Name: name}
	})
}

func TestAProjectMappingChoosesTheRepository(t *testing.T) {
	p := newPolling(t)
	p.poller.Rules.Projects = map[string]string{"Jidoka": "LeonBerner/jidoka", "airtime": "acme/airtime", "p-slip": "octocat/slip"}
	p.poller.Rules.Teams = map[string]string{"ENG": "octocat/fallback"}
	p.poller.Intake.Repositories = []string{"LeonBerner/jidoka", "acme/airtime", "octocat/slip", "octocat/fallback"}
	p.poll(t)
	p.now = p.now.Add(time.Minute)
	// By name in any case, by ID, and the team for a project with no mapping.
	p.linear.delegate("air", "ENG", "octo", p.now)
	p.linear.inProject("air", "p-air", "Airtime")
	p.linear.delegate("slip", "ENG", "octo", p.now.Add(time.Second))
	p.linear.inProject("slip", "p-slip", "Slip")
	p.linear.delegate("other", "ENG", "octo", p.now.Add(2*time.Second))
	p.linear.inProject("other", "p-other", "Other")
	p.linear.delegate("none", "ENG", "octo", p.now.Add(3*time.Second))
	p.poll(t)
	repos := map[string]string{}
	for _, job := range p.jobs(t) {
		repos[job.Title] = job.Repo
	}
	want := map[string]string{"Fix air": "acme/airtime", "Fix slip": "octocat/slip", "Fix other": "octocat/fallback", "Fix none": "octocat/fallback"}
	if len(repos) != len(want) {
		t.Fatalf("repos = %v", repos)
	}
	for title, repo := range want {
		if repos[title] != repo {
			t.Fatalf("repos = %v", repos)
		}
	}
}

func TestAProjectMappingWorksWithNoTeams(t *testing.T) {
	p := newPolling(t)
	p.poller.Rules.Projects = map[string]string{"Airtime": "acme/airtime"}
	p.poller.Rules.Teams = nil
	p.poller.Intake.Repositories = []string{"acme/airtime"}
	p.poll(t)
	p.now = p.now.Add(time.Minute)
	p.linear.delegate("air", "OPS", "octo", p.now)
	p.linear.inProject("air", "p-air", "Airtime")
	p.poll(t)
	if listed := p.jobs(t); len(listed) != 1 || listed[0].Repo != "acme/airtime" {
		t.Fatalf("jobs = %+v", listed)
	}
}

func TestAnIssueThatMapsToNoRepositoryIsToldOnce(t *testing.T) {
	p := newPolling(t)
	p.poller.Rules.Projects = map[string]string{"Jidoka": "LeonBerner/jidoka"}
	p.poll(t)
	p.now = p.now.Add(time.Minute)
	p.linear.delegate("lost", "OPS", "octo", p.now)
	p.linear.inProject("lost", "p-slip", "Slip")
	p.poll(t)
	if listed := p.jobs(t); len(listed) != 0 {
		t.Fatalf("jobs = %+v", listed)
	}
	if want := `issue OPS-lost ignored: project "Slip" and team "OPS" are not connected`; !strings.Contains(p.log.String(), want) {
		t.Fatalf("log lacks %q:\n%s", want, p.log)
	}
	comments := p.linear.news("lost")
	if len(comments) != 1 || !strings.Contains(comments[0], `its project "Slip" and team "OPS" are not connected to a repository`) || !strings.Contains(comments[0], "linear.projects") {
		t.Fatalf("comments = %q", comments)
	}

	// An edit to the issue does not repeat the comment.
	p.now = p.now.Add(time.Minute)
	p.linear.set("lost", func(issue *fakeIssue) { issue.UpdatedAt = p.now })
	p.poll(t)
	if comments := p.linear.news("lost"); len(comments) != 1 {
		t.Fatalf("comments = %q", comments)
	}

	// Handing it to Jidoka again tells it again.
	p.now = p.now.Add(time.Minute)
	p.linear.set("lost", func(issue *fakeIssue) {
		issue.UpdatedAt = p.now
		issue.History.Nodes = append(issue.History.Nodes, linearChange{CreatedAt: p.now, ActorID: "octo", ToDelegate: &linearUser{ID: appUser}})
	})
	p.poll(t)
	if comments := p.linear.news("lost"); len(comments) != 2 {
		t.Fatalf("comments = %q", comments)
	}
}

// setLabels has octo, who may start jobs, put labels on an issue.
func (f *fakeLinear) setLabels(id string, names ...string) {
	f.label(id, "octo", names...)
}

// label has by put labels on an issue when it was last updated, in place of
// the labels it had. An empty by leaves no history entry, as when the issue
// was created with them.
func (f *fakeLinear) label(id, by string, names ...string) {
	f.set(id, func(issue *fakeIssue) {
		issue.Labels.Nodes = make([]struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		}, len(names))
		var added []string
		for i, name := range names {
			issue.Labels.Nodes[i].ID, issue.Labels.Nodes[i].Name = fmt.Sprintf("label-%d", i), name
			added = append(added, issue.Labels.Nodes[i].ID)
		}
		if by != "" {
			issue.History.Nodes = append(issue.History.Nodes, linearChange{CreatedAt: issue.UpdatedAt, ActorID: by, AddedLabelIDs: added})
		}
	})
}

// A pipeline:<name> label chooses the pipeline only when someone who may start
// jobs put it on, or created the issue with it.
func TestLinearPipelineLabelCountsOnlyFromAnAllowedUser(t *testing.T) {
	p := newPolling(t)
	p.poller.Intake.Update("default", []string{"owner/repo"}, func(name string) (factory.Pipeline, bool) {
		return factory.Pipeline{Name: name}, name == "default" || name == "deploy"
	})
	p.poll(t)
	p.now = p.now.Add(time.Minute)
	p.linear.delegate("chosen", "ENG", "octo", p.now)
	p.linear.label("chosen", "mallory", "pipeline:deploy")
	p.linear.delegateAtCreation("made", "ENG", "octo", p.now.Add(time.Second), false)
	p.linear.label("made", "", "pipeline:deploy")
	p.poll(t)
	if listed := p.jobs(t); len(listed) != 1 || listed[0].Title != "Fix made" || listed[0].Agent != "deploy" {
		t.Fatalf("jobs = %+v, want only the one octo created with its label", listed)
	}
	if comments := p.linear.comments["chosen"]; len(comments) != 1 || !strings.Contains(comments[0], `"pipeline:deploy"`) {
		t.Fatalf("comments = %q, want one naming the label", comments)
	}
}

func TestLinearPipelineLabelRouting(t *testing.T) {
	p := newPolling(t)
	regionDefault := "us-east-1"
	pipelines := map[string]factory.Pipeline{
		"default": {Name: "default"},
		"spec-and-build": {
			Name:   "spec-and-build",
			Inputs: map[string]factory.Input{"region": {Default: &regionDefault}},
		},
		"cross-model-review": {Name: "cross-model-review"},
		"deploy": {
			Name: "deploy",
			Inputs: map[string]factory.Input{
				"environment": {Description: "Target environment"},
			},
		},
	}
	p.poller.Intake.Update("default", []string{"owner/repo"}, func(name string) (factory.Pipeline, bool) {
		pipeline, ok := pipelines[name]
		return pipeline, ok
	})

	p.poll(t)
	p.now = p.now.Add(time.Minute)

	// 1. No pipeline label -> falls back to source default.
	p.linear.delegate("plain", "ENG", "octo", p.now)
	p.linear.setLabels("plain", "bug", "backend")

	// 2. pipeline:<name> with mixed-case prefix and whitespace -> routes to spec-and-build and resolves default vars.
	p.linear.delegate("spec", "ENG", "octo", p.now.Add(time.Second))
	p.linear.setLabels("spec", "feature", " Pipeline: spec-and-build ")

	// 3. PIPELINE:<name> with an uppercase prefix -> routes to cross-model-review.
	p.linear.delegate("review", "ENG", "octo", p.now.Add(2*time.Second))
	p.linear.setLabels("review", "PIPELINE:cross-model-review")

	// 4. Duplicate labels agreeing on the same pipeline -> accepted cleanly.
	p.linear.delegate("agree", "ENG", "octo", p.now.Add(3*time.Second))
	p.linear.setLabels("agree", "pipeline:spec-and-build", "pipeline:spec-and-build")

	p.poll(t)

	byTitle := map[string]jobstore.Job{}
	for _, tk := range p.jobs(t) {
		byTitle[tk.Title] = tk
	}
	if len(byTitle) != 4 {
		t.Fatalf("jobs = %+v, want 4", byTitle)
	}
	if got := byTitle["Fix plain"].Agent; got != "default" {
		t.Fatalf("plain pipeline = %q, want default", got)
	}
	if tk := byTitle["Fix spec"]; tk.Agent != "spec-and-build" || tk.Vars["region"] != "us-east-1" {
		t.Fatalf("spec job = %+v, want agent=spec-and-build vars[region]=us-east-1", tk)
	}
	if got := byTitle["Fix review"].Agent; got != "cross-model-review" {
		t.Fatalf("review pipeline = %q, want cross-model-review", got)
	}
	if got := byTitle["Fix agree"].Agent; got != "spec-and-build" {
		t.Fatalf("agree pipeline = %q, want spec-and-build", got)
	}

	// Adding conflicting labels to an issue that already has a job must NOT post an error comment.
	p.now = p.now.Add(time.Minute)
	p.linear.setLabels("plain", "pipeline:spec-and-build", "pipeline:cross-model-review")
	p.linear.set("plain", func(issue *fakeIssue) { issue.UpdatedAt = p.now })
	p.poll(t)
	if comments := p.linear.news("plain"); len(comments) != 0 {
		t.Fatalf("already-started issue received unexpected comments: %q", comments)
	}
}

func TestLinearPipelineLabelValidationErrorsAndDedup(t *testing.T) {
	p := newPolling(t)
	pipelines := map[string]factory.Pipeline{
		"default":            {Name: "default"},
		"spec-and-build":     {Name: "spec-and-build"},
		"cross-model-review": {Name: "cross-model-review"},
		"deploy": {
			Name: "deploy",
			Inputs: map[string]factory.Input{
				"target":      {Description: "Target"},
				"environment": {Description: "Environment"},
			},
		},
	}
	p.poller.Intake.Update("default", []string{"owner/repo"}, func(name string) (factory.Pipeline, bool) {
		pipeline, ok := pipelines[name]
		return pipeline, ok
	})

	p.poll(t)
	p.now = p.now.Add(time.Minute)

	// 1. Unknown pipeline.
	p.linear.delegate("unknown", "ENG", "octo", p.now)
	p.linear.setLabels("unknown", "pipeline:does-not-exist")

	// 2. Pipeline with required inputs (no default).
	p.linear.delegate("req", "ENG", "octo", p.now.Add(time.Second))
	p.linear.setLabels("req", "pipeline:deploy")

	// 3. Conflicting pipeline: and pipeline: labels.
	p.linear.delegate("conflict", "ENG", "octo", p.now.Add(2*time.Second))
	p.linear.setLabels("conflict", "pipeline:spec-and-build", "pipeline:cross-model-review")

	// 4. Empty pipeline name after prefix.
	p.linear.delegate("empty", "ENG", "octo", p.now.Add(3*time.Second))
	p.linear.setLabels("empty", "pipeline:   ")

	// 5. Disallowed user with invalid pipeline label -> silently ignored (no comment).
	p.linear.delegate("outsider", "ENG", "mallory", p.now.Add(4*time.Second))
	p.linear.setLabels("outsider", "pipeline:does-not-exist")

	p.poll(t)

	// None of these may start a job or fall back to default.
	if listed := p.jobs(t); len(listed) != 0 {
		t.Fatalf("invalid pipeline issues started jobs: %+v", listed)
	}

	checks := []struct {
		id    string
		wants []string
	}{
		{"unknown", []string{`pipeline "does-not-exist" does not exist`}},
		{"req", []string{`pipeline "deploy"`, `required inputs (environment, target)`}},
		{"conflict", []string{`multiple conflicting pipeline labels`, `"cross-model-review"`, `"spec-and-build"`}},
		{"empty", []string{`does not name a pipeline`}},
	}
	for _, tc := range checks {
		comments := p.linear.news(tc.id)
		if len(comments) != 1 {
			t.Fatalf("%s comments = %q, want 1", tc.id, comments)
		}
		for _, want := range tc.wants {
			if !strings.Contains(comments[0], want) {
				t.Fatalf("%s comment = %q, want substring %q", tc.id, comments[0], want)
			}
		}
	}
	if comments := p.linear.news("outsider"); len(comments) != 0 {
		t.Fatalf("outsider received comment: %q", comments)
	}

	// Subsequent edits / comment-triggered updatedAt bumps must NOT duplicate comments.
	p.now = p.now.Add(time.Minute)
	for _, tc := range checks {
		p.linear.set(tc.id, func(issue *fakeIssue) { issue.UpdatedAt = p.now })
	}
	p.poll(t)
	for _, tc := range checks {
		if comments := p.linear.news(tc.id); len(comments) != 1 {
			t.Fatalf("%s comments after repeat poll = %q, want still 1", tc.id, comments)
		}
	}
	if listed := p.jobs(t); len(listed) != 0 {
		t.Fatalf("jobs after repeat poll = %+v, want 0", listed)
	}

	// Fixing the label on "unknown" causes the next poll to start the job with the valid pipeline.
	p.now = p.now.Add(time.Minute)
	p.linear.setLabels("unknown", "pipeline:spec-and-build")
	p.linear.set("unknown", func(issue *fakeIssue) { issue.UpdatedAt = p.now })
	p.poll(t)
	listed := p.jobs(t)
	if len(listed) != 1 || listed[0].Title != "Fix unknown" || listed[0].Agent != "spec-and-build" {
		t.Fatalf("jobs after fixing label = %+v, want Fix unknown with spec-and-build", listed)
	}
}

func TestLinearInvalidPipelineLiveReload(t *testing.T) {
	p := newPolling(t)
	p.poll(t)
	p.now = p.now.Add(time.Minute)

	// Initially only "default" is loaded; "spec-and-build" is rejected.
	p.linear.delegate("live", "ENG", "octo", p.now)
	p.linear.setLabels("live", "pipeline:spec-and-build")
	p.poll(t)
	if listed := p.jobs(t); len(listed) != 0 {
		t.Fatalf("jobs before reload = %+v, want 0", listed)
	}
	if comments := p.linear.news("live"); len(comments) != 1 || !strings.Contains(comments[0], `pipeline "spec-and-build" does not exist`) {
		t.Fatalf("comments before reload = %q", comments)
	}

	// Live reload adds "spec-and-build" via Intake.Update.
	p.poller.Intake.Update("default", []string{"owner/repo"}, func(name string) (factory.Pipeline, bool) {
		if name == "default" || name == "spec-and-build" {
			return factory.Pipeline{Name: name}, true
		}
		return factory.Pipeline{}, false
	})

	p.now = p.now.Add(time.Minute)
	p.linear.set("live", func(issue *fakeIssue) { issue.UpdatedAt = p.now })
	p.poll(t)
	listed := p.jobs(t)
	if len(listed) != 1 || listed[0].Agent != "spec-and-build" {
		t.Fatalf("jobs after live reload = %+v, want spec-and-build", listed)
	}
}

func TestALinearCommentWithAKeyIsCreatedOnce(t *testing.T) {
	p := newPolling(t)
	linear := p.poller.Tracker
	for range 2 {
		if err := linear.Comment(t.Context(), "issue-1", "Hello", "job:2:tracker:1"); err != nil {
			t.Fatalf("Comment: %v", err)
		}
	}
	if got := p.linear.comments["issue-1"]; len(got) != 1 {
		t.Fatalf("comments = %q, want one: the second create was refused as a duplicate", got)
	}
	if err := linear.Comment(t.Context(), "issue-1", "Another", "job:3:tracker:1"); err != nil {
		t.Fatalf("Comment: %v", err)
	}
	if got := p.linear.comments["issue-1"]; len(got) != 2 {
		t.Fatalf("comments = %q, want a second comment for another key", got)
	}
}

func TestALinearCommentWhoseAnswerWasLostIsNotCreatedAgain(t *testing.T) {
	p := newPolling(t)
	p.linear.lostAnswers = 1
	if err := p.poller.Tracker.Comment(t.Context(), "issue-1", "Hello", "job:2:tracker:1"); err != nil {
		t.Fatalf("Comment: %v", err)
	}
	if got := p.linear.comments["issue-1"]; len(got) != 1 {
		t.Fatalf("comments = %q, want one", got)
	}
}

func TestALinearCommentThatFailsForGoodStillFails(t *testing.T) {
	p := newPolling(t)
	p.linear.brokenComments = map[string]bool{"issue-1": true}
	if err := p.poller.Tracker.Comment(t.Context(), "issue-1", "Hello", "job:2:tracker:1"); err == nil {
		t.Fatal("Comment succeeded on an issue Linear refuses to comment on")
	}
}

func TestACommentIDIsAStableVersion4UUID(t *testing.T) {
	id := commentID("job:2:tracker:1")
	if id != commentID("job:2:tracker:1") || id == commentID("job:3:tracker:1") {
		t.Fatalf("commentID is not a function of the key: %s", id)
	}
	if !regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`).MatchString(id) {
		t.Fatalf("commentID = %q, want a UUID in v4 format", id)
	}
}

// refusingReplies is an orchestrator that refuses a reply with err while err is set.
type refusingReplies struct {
	orchestrator.Orchestrator
	err error
}

func (r *refusingReplies) Signal(ctx context.Context, jobID string, signal orchestrator.Signal) (jobstore.Job, error) {
	if _, reply := signal.(orchestrator.Reply); reply && r.err != nil {
		return jobstore.Job{}, r.err
	}
	return r.Orchestrator.Signal(ctx, jobID, signal)
}

// A reply to a job whose issue another job holds waits for a later poll, as
// one to a job that is still running does.
func TestRepliesWaitWhileAnotherJobHoldsTheIssue(t *testing.T) {
	for name, refusal := range map[string]error{
		"still working": jobs.ErrStillWorking,
		"issue taken":   &jobs.IssueTakenError{JobID: "j_other", Repo: "owner/repo", IssueNumber: 7},
	} {
		t.Run(name, func(t *testing.T) {
			p := newPolling(t)
			job := p.started(t)
			if _, _, err := p.store.Apply(t.Context(), job.ID, noChange("Which page?")); err != nil {
				t.Fatal(err)
			}
			p.poll(t)
			refuse := &refusingReplies{Orchestrator: p.poller.Intake.Orchestrator, err: refusal}
			p.poller.Intake.Orchestrator = refuse
			p.now = p.now.Add(time.Minute)
			p.linear.reply("a1", "octo", "The checkout page.", p.now)
			p.poll(t)
			if got := p.state(t, job.ID); got != jobs.Done {
				t.Fatalf("a refused reply ran the job: %q", got)
			}
			refuse.err = nil
			p.now = p.now.Add(time.Minute)
			p.poll(t)
			if got := p.state(t, job.ID); got != jobs.Working {
				t.Fatalf("the reply was lost: %q", got)
			}
		})
	}
}
