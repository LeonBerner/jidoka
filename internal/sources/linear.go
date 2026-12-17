package sources

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/LeonBerner/jidoka/internal/tracker"
	"io"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"
)

// LinearEndpoint is Linear's GraphQL API.
const LinearEndpoint = "https://api.linear.app/graphql"

const (
	// linearPage and linearHistory keep one query well inside Linear's
	// complexity limit.
	linearPage    = 25
	linearHistory = 20
	// maxLinearPages bounds one poll. Anything left is read on the next one.
	maxLinearPages  = 8
	maxLinearAnswer = 4 << 20
	// maxReplyPages bounds one read of replies. Replies are read whole or not
	// at all, so the cursor never moves past one that was not read.
	maxReplyPages = 40
)

// Linear reads issues given to the Jidoka app from Linear's API, moves them
// between states and comments on them. It is a Tracker.
//
// An issue is given to the app when the app is its delegate, which is how
// Linear hands work to an agent while a person stays the assignee, or when the
// app is its assignee, which older workspaces still do.
type Linear struct {
	// Token is a fixed Linear access token, such as LINEAR_API_TOKEN.
	Token string
	// Credentials, when set, get and renew the token instead.
	Credentials *LinearCredentials
	// AppUserID is the app's Linear user. Issues delegated or assigned to it
	// are work, in any team. TrackerRules decide where each one runs.
	AppUserID string
	Endpoint  string
	Client    *http.Client
}

var _ tracker.Tracker = (*Linear)(nil)

func (l *Linear) Name() string { return "linear" }

// Scope is empty: Jidoka takes work from one Linear workspace.
func (l *Linear) Scope() string { return "" }

// Unrouted names the linear section's projects and teams, which map issues to
// repositories.
func (l *Linear) Unrouted(reason string) string {
	return "Jidoka cannot start a job for this issue: its " + reason + " to a repository.\n\n" +
		"Map the project in `linear.projects` or the team in `linear.teams` in Jidoka's config, then hand the issue to Jidoka again."
}

type linearIssue struct {
	ID          string    `json:"id"`
	Identifier  string    `json:"identifier"`
	Title       string    `json:"title"`
	Description string    `json:"description"`
	URL         string    `json:"url"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
	// Creator is who created the issue. It is nil for issues Linear made
	// itself, such as from an integration with no user.
	Creator *linearUser `json:"creator"`
	Team    struct {
		Key string `json:"key"`
	} `json:"team"`
	Project *struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"project"`
	Labels struct {
		Nodes []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"nodes"`
	} `json:"labels"`
	History struct {
		Nodes []linearChange `json:"nodes"`
		// PageInfo says whether Linear left out older history: the
		// query reads at most linearHistory entries.
		PageInfo struct {
			HasNextPage bool `json:"hasNextPage"`
		} `json:"pageInfo"`
	} `json:"history"`
}

// linearChange is one entry in an issue's history.
type linearChange struct {
	CreatedAt       time.Time   `json:"createdAt"`
	ActorID         string      `json:"actorId"`
	ToAssigneeID    string      `json:"toAssigneeId"`
	ToDelegate      *linearUser `json:"toDelegate"`
	AddedLabelIDs   []string    `json:"addedLabelIds"`
	RemovedLabelIDs []string    `json:"removedLabelIds"`
}

// history is the issue's history as read, and whether Linear cut it short.
// Linear lists history newest first and leaves out what is past
// linearHistory, so the entries left out are older than every entry read only
// when the page read is newest first. A cut page in any other order is not
// trusted at all, and ok is false.
func (issue linearIssue) history() (history []linearChange, cut, ok bool) {
	history, cut = issue.History.Nodes, issue.History.PageInfo.HasNextPage
	newestFirst := slices.IsSortedFunc(history, func(a, b linearChange) int { return b.CreatedAt.Compare(a.CreatedAt) })
	return history, cut, !cut || newestFirst
}

// labelledBy finds who put the label with this ID on the issue: the actor of
// the latest history entry that added or removed it, which is no one for a
// removal or for an entry with no actor. A label no entry mentions was on the
// issue when it was created, so its creator put it on. When Linear left some
// history out, a label no entry read mentions was put on by someone unknown.
func (issue linearIssue) labelledBy(label string) string {
	history, cut, ok := issue.history()
	if !ok {
		return ""
	}
	var latest *linearChange
	for index, entry := range history {
		changed := slices.Contains(entry.AddedLabelIDs, label) || slices.Contains(entry.RemovedLabelIDs, label)
		if changed && (latest == nil || entry.CreatedAt.After(latest.CreatedAt)) {
			latest = &history[index]
		}
	}
	switch {
	case latest != nil && slices.Contains(latest.AddedLabelIDs, label):
		return latest.ActorID
	case latest == nil && !cut && issue.Creator != nil:
		return issue.Creator.ID
	}
	return ""
}

// givenToApp is the part of an issue filter that matches issues delegated or
// assigned to the app.
func (l *Linear) givenToApp() string {
	return fmt.Sprintf(`or: [{delegate: {id: {eq: %[1]s}}}, {assignee: {id: {eq: %[1]s}}}]`, quote(l.AppUserID))
}

// Assignments returns the issues delegated or assigned to the app and updated
// after since, oldest first. Issues in every team are read, so one that maps
// to no repository can be told why it starts no job.
func (l *Linear) Assignments(ctx context.Context, since time.Time) ([]tracker.Assignment, error) {
	query := fmt.Sprintf(`query Assigned($after: String) {
  issues(first: %d, after: $after, orderBy: updatedAt, filter: {%s, updatedAt: {gt: %s}}) {
    nodes { id identifier title description url createdAt updatedAt creator { id } team { key } project { id name } labels { nodes { id name } }
      history(first: %d) { nodes { createdAt actorId toAssigneeId toDelegate { id } addedLabelIds removedLabelIds } pageInfo { hasNextPage } } }
    pageInfo { hasNextPage endCursor }
  }
}`, linearPage, l.givenToApp(), quote(since.UTC().Format(time.RFC3339Nano)), linearHistory)
	var assignments []tracker.Assignment
	var after *string
	for page := 0; page < maxLinearPages; page++ {
		var answer struct {
			Issues struct {
				Nodes    []linearIssue `json:"nodes"`
				PageInfo struct {
					HasNextPage bool   `json:"hasNextPage"`
					EndCursor   string `json:"endCursor"`
				} `json:"pageInfo"`
			} `json:"issues"`
		}
		if err := l.do(ctx, query, map[string]any{"after": after}, &answer); err != nil {
			return nil, err
		}
		for _, issue := range answer.Issues.Nodes {
			assignments = append(assignments, l.assignment(issue))
		}
		if !answer.Issues.PageInfo.HasNextPage {
			break
		}
		cursor := answer.Issues.PageInfo.EndCursor
		after = &cursor
	}
	sort.SliceStable(assignments, func(a, b int) bool { return assignments[a].UpdatedAt.Before(assignments[b].UpdatedAt) })
	return assignments, nil
}

func (l *Linear) assignment(issue linearIssue) tracker.Assignment {
	actor, at := l.givenBy(issue)
	assignment := tracker.Assignment{
		Key:        "linear:" + issue.ID,
		Issue:      issue.ID,
		Identifier: issue.Identifier,
		Title:      issue.Title,
		Body:       issue.Description,
		URL:        issue.URL,
		Team:       issue.Team.Key,
		Actor:      tracker.User{ID: actor},
		GivenAt:    at,
		UpdatedAt:  issue.UpdatedAt,
	}
	if issue.Project != nil {
		assignment.ProjectID, assignment.Project = issue.Project.ID, issue.Project.Name
	}
	for _, label := range issue.Labels.Nodes {
		if label.Name != "" {
			assignment.Labels = append(assignment.Labels, tracker.Label{Name: label.Name, By: tracker.User{ID: issue.labelledBy(label.ID)}})
		}
	}
	return assignment
}

// givenBy finds who gave the issue to the app, and when: the actor of the
// latest history entry that delegated or assigned it to the app. An entry with
// no actor, such as one an integration or a Linear automation made, leaves who
// gave it unknown. An issue given to the app as it was created often has no
// such entry, as Linear folds the delegation into the creation, so then it is
// whoever created the issue. A cut history never falls back to the creator, as
// the entry that gave the issue may be among those left out.
func (l *Linear) givenBy(issue linearIssue) (string, time.Time) {
	history, cut, ok := issue.history()
	if !ok {
		return "", time.Time{}
	}
	var latest *linearChange
	for index, entry := range history {
		given := entry.ToDelegate.is(l.AppUserID) || entry.ToAssigneeID == l.AppUserID
		if given && (latest == nil || entry.CreatedAt.After(latest.CreatedAt)) {
			latest = &history[index]
		}
	}
	switch {
	case latest != nil:
		return latest.ActorID, latest.CreatedAt
	case !cut && issue.Creator != nil:
		return issue.Creator.ID, issue.CreatedAt
	}
	return "", time.Time{}
}

// Comment posts body on an issue as the app. With a key, the comment's ID is
// derived from it, so Linear refuses a second create of the same comment. The
// attempt then reads the comment back: one that exists was created by an earlier
// attempt, which makes this one a success. An attempt whose answer was lost finds
// its own comment the same way.
func (l *Linear) Comment(ctx context.Context, issue, body, key string) error {
	var answer struct {
		CommentCreate struct {
			Success bool `json:"success"`
		} `json:"commentCreate"`
	}
	variables := map[string]any{"issue": issue, "body": body}
	mutation := `mutation Comment($issue: String!, $body: String!) { commentCreate(input: {issueId: $issue, body: $body}) { success } }`
	if key != "" {
		variables["id"] = commentID(key)
		mutation = `mutation Comment($issue: String!, $body: String!, $id: String!) { commentCreate(input: {issueId: $issue, body: $body, id: $id}) { success } }`
	}
	err := l.do(ctx, mutation, variables, &answer)
	if err == nil && !answer.CommentCreate.Success {
		err = errors.New("linear did not create the comment")
	}
	if err != nil && key != "" && l.hasComment(ctx, commentID(key)) {
		return nil
	}
	return err
}

// commentID is the ID Linear is given for a comment's key: the same UUID every
// time, in the v4 format Linear's CommentCreateInput.id documents.
func commentID(key string) string {
	sum := sha256.Sum256([]byte("jidoka-linear-comment:" + key))
	id := sum[:16]
	id[6] = id[6]&0x0f | 0x40
	id[8] = id[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", id[0:4], id[4:6], id[6:8], id[8:10], id[10:16])
}

// hasComment reports whether Linear has the comment with this ID. Linear answers
// with an error for one it does not have, so any failure reads as "no".
func (l *Linear) hasComment(ctx context.Context, id string) bool {
	var answer struct {
		Comment struct {
			ID string `json:"id"`
		} `json:"comment"`
	}
	err := l.do(ctx, `query Comment($id: String!) { comment(id: $id) { id } }`, map[string]any{"id": id}, &answer)
	return err == nil && answer.Comment.ID == id
}

// Start moves an issue to its team's In Progress state, or the first started
// state if the team has none by that name, and says Jidoka is on it. An issue
// already in a started state, such as In Review on a rerun, stays where it is,
// as Linear asks of agents. One in a completed or canceled state is moved:
// only a person running the job again starts it there, and a job whose issue
// is not started is cancelled.
func (l *Linear) Start(ctx context.Context, issue, key string) error {
	current, states, err := l.teamStates(ctx, issue)
	if err != nil {
		return err
	}
	if current != "started" {
		state, ok := pickState(states, "started", "In Progress")
		if !ok {
			return errors.New("linear: the team has no started state")
		}
		if err := l.move(ctx, issue, state); err != nil {
			return err
		}
	}
	return l.Comment(ctx, issue, acknowledgement, key)
}

// acknowledgement is Jidoka's comment when it starts a job on an issue.
const acknowledgement = "Jidoka is working on this. It will comment here with the pull request, or with what it found if no change is needed."

// Review moves an issue to its team's started state named In Review, if the
// team has one, and comments. A team with none keeps the issue where it is.
func (l *Linear) Review(ctx context.Context, issue, comment, key string) error {
	_, states, err := l.teamStates(ctx, issue)
	if err != nil {
		return err
	}
	for _, state := range states {
		if state.Type == "started" && strings.EqualFold(state.Name, "In Review") {
			if err := l.move(ctx, issue, state.ID); err != nil {
				return err
			}
			break
		}
	}
	return l.Comment(ctx, issue, comment, key)
}

// Fail moves an issue back to its team's first unstarted state, such as Todo,
// and comments why.
func (l *Linear) Fail(ctx context.Context, issue, reason, key string) error {
	_, states, err := l.teamStates(ctx, issue)
	if err != nil {
		return err
	}
	state, ok := pickState(states, "unstarted", "Todo")
	if !ok {
		return errors.New("linear: the team has no unstarted state")
	}
	if err := l.move(ctx, issue, state); err != nil {
		return err
	}
	return l.Comment(ctx, issue, "Jidoka's job failed: "+reason+"\n\nReply here to tell it what to change, and it will run again.", key)
}

// Return moves an issue back to its team's first unstarted state, such as
// Todo, and comments.
func (l *Linear) Return(ctx context.Context, issue, comment, key string) error {
	_, states, err := l.teamStates(ctx, issue)
	if err != nil {
		return err
	}
	state, ok := pickState(states, "unstarted", "Todo")
	if !ok {
		return errors.New("linear: the team has no unstarted state")
	}
	if err := l.move(ctx, issue, state); err != nil {
		return err
	}
	return l.Comment(ctx, issue, comment, key)
}

// Replies returns comments by anyone but the app on issues delegated or
// assigned to the app, created after since, oldest first. Only those on an
// issue with a job are used.
func (l *Linear) Replies(ctx context.Context, since, until time.Time) ([]tracker.Reply, error) {
	window := fmt.Sprintf("gt: %s", quote(since.UTC().Format(time.RFC3339Nano)))
	if !until.IsZero() {
		window += fmt.Sprintf(", lte: %s", quote(until.UTC().Format(time.RFC3339Nano)))
	}
	query := fmt.Sprintf(`query Replies($after: String) {
  comments(first: %d, after: $after, orderBy: createdAt, filter: {createdAt: {%s}, user: {id: {neq: %s}}, issue: {%s}}) {
    nodes { id body createdAt user { id } issue { id } }
    pageInfo { hasNextPage endCursor }
  }
}`, linearPage, window, quote(l.AppUserID), l.givenToApp())
	var replies []tracker.Reply
	var after *string
	for page := 0; ; page++ {
		if page == maxReplyPages {
			return nil, fmt.Errorf("linear: more than %d replies since %s: %w", maxReplyPages*linearPage, since.Format(time.RFC3339), tracker.ErrTooManyReplies)
		}
		var answer struct {
			Comments struct {
				Nodes []struct {
					ID        string    `json:"id"`
					Body      string    `json:"body"`
					CreatedAt time.Time `json:"createdAt"`
					User      *struct {
						ID string `json:"id"`
					} `json:"user"`
					Issue struct {
						ID string `json:"id"`
					} `json:"issue"`
				} `json:"nodes"`
				PageInfo struct {
					HasNextPage bool   `json:"hasNextPage"`
					EndCursor   string `json:"endCursor"`
				} `json:"pageInfo"`
			} `json:"comments"`
		}
		if err := l.do(ctx, query, map[string]any{"after": after}, &answer); err != nil {
			return nil, err
		}
		for _, comment := range answer.Comments.Nodes {
			// A comment with no user came from an integration, not a person.
			if comment.User == nil || comment.User.ID == l.AppUserID || strings.TrimSpace(comment.Body) == "" {
				continue
			}
			replies = append(replies, tracker.Reply{Key: "linear:" + comment.Issue.ID, ID: comment.ID, Issue: comment.Issue.ID, Author: tracker.User{ID: comment.User.ID}, Body: comment.Body, CreatedAt: comment.CreatedAt})
		}
		if !answer.Comments.PageInfo.HasNextPage {
			break
		}
		cursor := answer.Comments.PageInfo.EndCursor
		after = &cursor
	}
	sort.SliceStable(replies, func(a, b int) bool { return replies[a].CreatedAt.Before(replies[b].CreatedAt) })
	return replies, nil
}

// Finish moves an issue to its team's Done state, or the first completed state
// if the team has none by that name.
func (l *Linear) Finish(ctx context.Context, issue, _ string) error {
	_, states, err := l.teamStates(ctx, issue)
	if err != nil {
		return err
	}
	state, ok := pickState(states, "completed", "Done")
	if !ok {
		return errors.New("linear: the team has no completed state")
	}
	return l.move(ctx, issue, state)
}

// States reads whether each issue is still delegated or assigned to the app,
// and started. Removing the app as delegate counts as unassigning it.
func (l *Linear) States(ctx context.Context, issues []string) (map[string]tracker.IssueState, error) {
	states := map[string]tracker.IssueState{}
	for len(issues) > 0 {
		batch := issues[:min(len(issues), linearPage)]
		issues = issues[len(batch):]
		var answer struct {
			Issues struct {
				Nodes []struct {
					ID       string      `json:"id"`
					Assignee *linearUser `json:"assignee"`
					Delegate *linearUser `json:"delegate"`
					State    struct {
						Type string `json:"type"`
					} `json:"state"`
				} `json:"nodes"`
			} `json:"issues"`
		}
		query := `query States($ids: [ID!]) { issues(first: 50, filter: {id: {in: $ids}}) { nodes { id assignee { id } delegate { id } state { type } } } }`
		if err := l.do(ctx, query, map[string]any{"ids": batch}, &answer); err != nil {
			return nil, err
		}
		for _, node := range answer.Issues.Nodes {
			states[node.ID] = tracker.IssueState{
				Assigned: node.Delegate.is(l.AppUserID) || node.Assignee.is(l.AppUserID),
				Active:   node.State.Type == "started",
			}
		}
	}
	return states, nil
}

type linearUser struct {
	ID string `json:"id"`
}

func (u *linearUser) is(id string) bool { return u != nil && u.ID == id }

type linearState struct {
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	Type     string  `json:"type"`
	Position float64 `json:"position"`
}

// teamStates reads the type of the issue's state, such as started, and every
// state on its team's board.
func (l *Linear) teamStates(ctx context.Context, issue string) (string, []linearState, error) {
	var answer struct {
		Issue *struct {
			State struct {
				Type string `json:"type"`
			} `json:"state"`
			Team struct {
				States struct {
					Nodes []linearState `json:"nodes"`
				} `json:"states"`
			} `json:"team"`
		} `json:"issue"`
	}
	query := `query TeamStates($issue: String!) { issue(id: $issue) { state { type } team { states { nodes { id name type position } } } } }`
	if err := l.do(ctx, query, map[string]any{"issue": issue}, &answer); err != nil {
		return "", nil, err
	}
	if answer.Issue == nil {
		return "", nil, errors.New("linear: the issue is gone")
	}
	return answer.Issue.State.Type, answer.Issue.Team.States.Nodes, nil
}

// pickState chooses the state of a type with the given name, or else the
// first state of that type on the team's board.
func pickState(states []linearState, kind, name string) (string, bool) {
	var first *linearState
	for i, state := range states {
		if state.Type != kind {
			continue
		}
		if strings.EqualFold(state.Name, name) {
			return state.ID, true
		}
		if first == nil || state.Position < first.Position {
			first = &states[i]
		}
	}
	if first == nil {
		return "", false
	}
	return first.ID, true
}

func (l *Linear) move(ctx context.Context, issue, state string) error {
	var answer struct {
		IssueUpdate struct {
			Success bool `json:"success"`
		} `json:"issueUpdate"`
	}
	mutation := `mutation Move($issue: String!, $state: String!) { issueUpdate(id: $issue, input: {stateId: $state}) { success } }`
	if err := l.do(ctx, mutation, map[string]any{"issue": issue, "state": state}, &answer); err != nil {
		return err
	}
	if !answer.IssueUpdate.Success {
		return errors.New("linear did not update the issue")
	}
	return nil
}

func quote(value any) string {
	data, _ := json.Marshal(value)
	return string(data)
}

func (l *Linear) do(ctx context.Context, query string, variables map[string]any, into any) error {
	body, err := json.Marshal(map[string]any{"query": query, "variables": variables})
	if err != nil {
		return err
	}
	token := l.Token
	if l.Credentials != nil {
		if token, err = l.Credentials.Token(ctx); err != nil {
			return err
		}
	}
	err = l.send(ctx, body, token, into)
	// A token from the client credentials can be revoked or expire early. Get
	// a new one once and try again.
	if errors.Is(err, errLinearUnauthorized) && l.Credentials != nil {
		if token, err = l.Credentials.Renew(ctx, token); err != nil {
			return err
		}
		err = l.send(ctx, body, token, into)
	}
	return err
}

// errLinearUnauthorized is Linear turning the access token down.
var errLinearUnauthorized = errors.New("linear turned down the access token")

func (l *Linear) send(ctx context.Context, body []byte, token string, into any) error {
	endpoint := l.Endpoint
	if endpoint == "" {
		endpoint = LinearEndpoint
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	// A personal API key is sent as it is. An app's OAuth token is a bearer token.
	if strings.HasPrefix(token, "lin_api_") {
		request.Header.Set("Authorization", token)
	} else {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	client := l.Client
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, maxLinearAnswer))
	if err != nil {
		return err
	}
	if response.StatusCode == http.StatusTooManyRequests {
		return fmt.Errorf("linear: %w", ErrRateLimited)
	}
	if response.StatusCode == http.StatusUnauthorized {
		return fmt.Errorf("linear: status 401: %w", errLinearUnauthorized)
	}
	var answer struct {
		Data   json.RawMessage `json:"data"`
		Errors []struct {
			Message    string `json:"message"`
			Extensions struct {
				Code string `json:"code"`
			} `json:"extensions"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(data, &answer); err != nil {
		return fmt.Errorf("linear: status %d: the answer is not JSON", response.StatusCode)
	}
	if len(answer.Errors) > 0 {
		first := answer.Errors[0]
		switch first.Extensions.Code {
		case "RATELIMITED":
			return fmt.Errorf("linear: %w", ErrRateLimited)
		case "AUTHENTICATION_ERROR":
			return fmt.Errorf("linear: %s: %w", first.Message, errLinearUnauthorized)
		}
		return fmt.Errorf("linear: %s", first.Message)
	}
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("linear: status %d", response.StatusCode)
	}
	return json.Unmarshal(answer.Data, into)
}
