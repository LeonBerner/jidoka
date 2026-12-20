package controlplane

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"strings"
	"testing"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/fakegh"
	"github.com/LeonBerner/jidoka/internal/identity"
	"github.com/LeonBerner/jidoka/internal/jobs/access"
	"github.com/LeonBerner/jidoka/internal/runs"
)

// Every RPC says what it needs on the forge, so a new one that makes Jidoka act
// cannot forget to.
func TestEveryMethodDeclaresItsForgePermission(t *testing.T) {
	for _, method := range contractMethods() {
		if methodForgePermission(method) == jidokav1.ForgePermission_FORGE_PERMISSION_UNSPECIFIED {
			t.Errorf("%s has no (jidoka.v1.forge_permission) option", method.FullName())
		}
	}
}

// unlinkedPeople are a team none of whose members has an account on a forge.
type unlinkedPeople struct{ access.People }

func (p unlinkedPeople) Person(ctx context.Context, id string) (access.Person, error) {
	person, err := p.People.Person(ctx, id)
	person.Accounts = nil
	return person, err
}

// forgeSays is what the forge answers about the member who calls, the member
// "dev" of teamSessions.
var forgeSays = []struct {
	name string
	set  func(*fixture)
	// code and reason are how a method that needs write access refuses them. The
	// empty code lets them through.
	code, reason string
	// hidden is the code when it acts on a job or an automation that is there
	// already, which they may not read. It is empty when they may, and are told the
	// reason.
	hidden string
}{
	{"who may write", func(f *fixture) { f.github.SetPermission(2, "write") }, "", "", ""},
	{"who may only read", func(f *fixture) { f.github.SetPermission(2, "read") }, "permission_denied", "dev may only read it on GitHub, and this needs write access", ""},
	{"who may not read", func(f *fixture) { f.github.SetPermission(2, "none") }, "permission_denied", "dev has no access to it on GitHub", "not_found"},
	{"who has no account there", func(f *fixture) {
		f.github.SetPermission(2, "write")
		f.server.access.People = unlinkedPeople{f.server.access.People}
	}, "permission_denied", "dev has no linked account on github.com", "not_found"},
	{"the forge does not answer about", func(f *fixture) {
		f.github.SetPermission(2, "write")
		f.github.FailOn("permission", "gh: Server Error (HTTP 502)")
	}, "unavailable", "GitHub did not say what dev may do there", "unavailable"},
}

// writeCalls set up what each method that writes needs, and return a call of it
// that nothing but the caller's permission can refuse.
var writeCalls = map[string]func(*testing.T, *fixture) map[string]any{
	"jidoka.v1.JobService.CreateJob": func(t *testing.T, f *fixture) map[string]any {
		f.connect(t)
		return map[string]any{"key": "new", "pipeline": "default", "repository": "owner/repo", "prompt": "Do it"}
	},
	"jidoka.v1.JobService.RerunJob": func(t *testing.T, f *fixture) map[string]any { return map[string]any{"jobId": f.failedJob(t)} },
	"jidoka.v1.JobService.ReplyJob": func(t *testing.T, f *fixture) map[string]any {
		return map[string]any{"jobId": f.failedJob(t), "message": "Try again"}
	},
	"jidoka.v1.JobService.ApproveGate": func(t *testing.T, f *fixture) map[string]any { return map[string]any{"jobId": f.waitingJob(t)} },
	"jidoka.v1.JobService.DenyGate":    func(t *testing.T, f *fixture) map[string]any { return map[string]any{"jobId": f.waitingJob(t)} },
	"jidoka.v1.JobService.MergePullRequest": func(t *testing.T, f *fixture) map[string]any {
		return map[string]any{"jobId": f.handOver(t, "merge:access", highRisk).Id}
	},
	"jidoka.v1.AutomationService.CreateAutomation": func(t *testing.T, f *fixture) map[string]any {
		f.connect(t)
		return map[string]any{"name": "nightly", "spec": map[string]any{"repository": "owner/repo", "pipeline": "default", "prompt": "Look"}}
	},
	"jidoka.v1.AutomationService.UpdateAutomation": func(t *testing.T, f *fixture) map[string]any {
		f.saveAutomation(t)
		return map[string]any{"name": "nightly", "spec": map[string]any{"repository": "owner/repo", "pipeline": "default", "prompt": "Look again"}}
	},
	"jidoka.v1.AutomationService.RunAutomation": func(t *testing.T, f *fixture) map[string]any {
		f.saveAutomation(t)
		return map[string]any{"name": "nightly"}
	},
}

func (f *fixture) saveAutomation(t *testing.T) {
	t.Helper()
	f.connect(t)
	if _, err := f.createAutomation(t, "nightly", automationSpec("Look")); err != nil {
		t.Fatal(err)
	}
}

// failedJob is a job whose run failed, which can be run again or replied to.
func (f *fixture) failedJob(t *testing.T) string {
	t.Helper()
	return f.endRun(t, runnerv1.Completion{State: string(runs.Failed), FailedStep: "work", Error: "it broke"})
}

// waitingJob is a job that waits at a gate.
func (f *fixture) waitingJob(t *testing.T) string {
	t.Helper()
	return f.endRun(t, runnerv1.Completion{
		State: string(runs.Waiting), GateStep: "approve-spec", GateDetails: "spec",
		Checkpoint: &runnerv1.Checkpoint{FailedStep: "approve-spec", HeadSHA: "111", Patch: []byte("p")},
	})
}

func (f *fixture) endRun(t *testing.T, completion runnerv1.Completion) string {
	t.Helper()
	f.server.engine.Factory.Pipelines["default"] = factory.Pipeline{Name: "default", Steps: []runnerv1.Step{
		{Name: "work", Run: "true"},
		{Name: "approve-spec", Gate: &runnerv1.Gate{TimeoutMillis: 1000000, Message: "Review spec"}},
		{Name: "build", Run: "true"},
	}}
	job := f.assign(t, "access")
	advance(t, f.server.engine, job.ID)
	request := f.mustNextRun(t, f.token, stepsHello)
	f.mustComplete(t, f.token, request.RunID, completion)
	return job.ID
}

// A method that writes does so only for someone the forge lets write to the
// repository. Every refusal is in the audit log with its reason, and changes
// nothing. The answer says why, unless it would tell of something that they may
// not read.
func TestAWriteNeedsWriteAccessOnTheForge(t *testing.T) {
	for _, method := range contractMethods() {
		name := string(method.FullName())
		if methodForgePermission(method) != jidokav1.ForgePermission_FORGE_PERMISSION_WRITE {
			if writeCalls[name] != nil {
				t.Errorf("%s writes, but does not declare it", name)
			}
			continue
		}
		setUp := writeCalls[name]
		if setUp == nil {
			// No forge is asked about an admin, and nobody else gets this far.
			if methodAccess(method) != jidokav1.Access_ACCESS_ADMIN {
				t.Errorf("%s needs write access on the forge, and no test calls it without", name)
			}
			continue
		}
		for _, says := range forgeSays {
			t.Run(string(method.Name())+" by a member "+says.name, func(t *testing.T) {
				f := newFixture(t)
				_, member, _ := f.teamSessions(t)
				f.github.SetAccount(2, "dev")
				body := setUp(t, f)
				var audit bytes.Buffer
				f.server.auditLog = newAuditLogger(&audit)
				says.set(f)
				if says.hidden != "" && !strings.HasPrefix(string(method.Name()), "Create") {
					f.checkHiddenWrite(t, procedureOf(method), member, body, says.hidden, says.reason, &audit)
					return
				}
				f.checkWrite(t, procedureOf(method), "", member, body, says.code, says.reason, &audit)
			})
		}
	}
}

// A member's API token may do what the member may. A token made on the host acts
// for the operator, whom no forge is asked about.
func TestATokenWritesAsWhoeverMadeIt(t *testing.T) {
	for _, says := range forgeSays {
		t.Run("a token of a member "+says.name, func(t *testing.T) {
			f := newFixture(t)
			f.teamSessions(t)
			f.github.SetAccount(2, "dev")
			dev, err := f.identity.UserByAccount(t.Context(), identity.GitHubHost, "2")
			if err != nil {
				t.Fatal(err)
			}
			token, err := f.identity.CreateScopedToken(t.Context(), "dev-laptop", identity.RoleOperator, identity.ScopeRun, identity.Maker{UserID: dev.ID})
			if err != nil {
				t.Fatal(err)
			}
			var audit bytes.Buffer
			f.server.auditLog = newAuditLogger(&audit)
			says.set(f)
			f.checkWrite(t, "/api/jidoka.v1.JobService/CreateJob", token, nil, writeCalls["jidoka.v1.JobService.CreateJob"](t, f), says.code, says.reason, &audit)
		})
	}
	t.Run("a token made on the host", func(t *testing.T) {
		f := newFixture(t)
		body := writeCalls["jidoka.v1.JobService.CreateJob"](t, f)
		f.github.FailOn("permission", "gh: Server Error (HTTP 502)")
		f.checkWrite(t, "/api/jidoka.v1.JobService/CreateJob", f.newScopedToken(t, "ci", identity.ScopeRun), nil, body, "", "", &bytes.Buffer{})
	})
	t.Run("an admin", func(t *testing.T) {
		f := newFixture(t)
		admin, _, _ := f.teamSessions(t)
		body := writeCalls["jidoka.v1.JobService.CreateJob"](t, f)
		f.github.FailOn("permission", "gh: Server Error (HTTP 502)")
		f.checkWrite(t, "/api/jidoka.v1.JobService/CreateJob", "", admin, body, "", "", &bytes.Buffer{})
	})
}

// checkWrite makes a call and checks the answer and the audit log. If code is
// empty, they must show that the call was let through. If not, they must show
// that it was refused with code and reason.
func (f *fixture) checkWrite(t *testing.T, procedure, token string, cookie *http.Cookie, body map[string]any, code, reason string, audit *bytes.Buffer) {
	t.Helper()
	merged, jobs := len(f.github.Merged()), len(f.jobList(t, &jidokav1.ListJobsRequest{}).Jobs)
	response := curl(t, f.http.Config.Handler, http.MethodPost, f.http.URL+procedure, token, body, cookie)
	refused := strings.Contains(audit.String(), `"action":"forge.write.refused"`)
	if code == "" {
		if response.Code != http.StatusOK || refused {
			t.Fatalf("%s = %d: %s, want it let through; audit = %s", procedure, response.Code, response.Body, audit)
		}
		return
	}
	if got := decodeField(t, response.Body.Bytes(), "code"); got != code {
		t.Fatalf("%s = %d: %s, want %s", procedure, response.Code, response.Body, code)
	}
	if message := decodeField(t, response.Body.Bytes(), "message"); !strings.Contains(message, reason) || !strings.Contains(message, "Jidoka will not ") {
		t.Fatalf("message = %q, want it to say %q", message, reason)
	}
	if !refused || !strings.Contains(audit.String(), `"outcome":"denied"`) || !strings.Contains(audit.String(), reason) {
		t.Fatalf("audit = %s, want the refusal and its reason", audit)
	}
	if got := len(f.github.Merged()); got != merged {
		t.Fatalf("a refused call merged a pull request")
	}
	if got := len(f.jobList(t, &jidokav1.ListJobsRequest{}).Jobs); got != jobs {
		t.Fatalf("a refused call started a job")
	}
}

// checkHiddenWrite makes a call that acts on a job or an automation the caller may
// not read. It checks that the answer does not tell that it is there, and that the
// audit log has why.
func (f *fixture) checkHiddenWrite(t *testing.T, procedure string, cookie *http.Cookie, body map[string]any, code, reason string, audit *bytes.Buffer) {
	t.Helper()
	merged, jobs := len(f.github.Merged()), len(f.jobList(t, &jidokav1.ListJobsRequest{}).Jobs)
	response := curl(t, f.http.Config.Handler, http.MethodPost, f.http.URL+procedure, "", body, cookie)
	answer := response.Body.String()
	if got := decodeField(t, response.Body.Bytes(), "code"); got != code || strings.Contains(answer, "owner/repo") || strings.Contains(answer, "GitHub") {
		t.Fatalf("%s = %d: %s, want %s and nothing of the repository", procedure, response.Code, answer, code)
	}
	if got := strings.Count(audit.String(), `"action":"forge.write.refused"`); got != 1 || !strings.Contains(audit.String(), `"repository":"owner/repo"`) || !strings.Contains(audit.String(), reason) {
		t.Fatalf("audit = %s, want one refusal with the repository and %q", audit, reason)
	}
	if len(f.github.Merged()) != merged || len(f.jobList(t, &jidokav1.ListJobsRequest{}).Jobs) != jobs {
		t.Fatal("a refused call merged a pull request or started a job")
	}
	if code != "not_found" {
		return
	}
	key := "name"
	if body["jobId"] != nil {
		key = "jobId"
	}
	id := body[key].(string)
	missing := maps.Clone(body)
	missing[key] = "missing"
	nothing := curl(t, f.http.Config.Handler, http.MethodPost, f.http.URL+procedure, "", missing, cookie)
	if want := strings.ReplaceAll(nothing.Body.String(), "missing", id); response.Code != nothing.Code || answer != want {
		t.Fatalf("%s = %d: %s, want what one that does not exist gets, %d: %s", procedure, response.Code, answer, nothing.Code, want)
	}
}

// decodeField is one string field of a JSON answer.
func decodeField(t *testing.T, body []byte, field string) string {
	t.Helper()
	var fields map[string]any
	if err := json.Unmarshal(body, &fields); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	value, _ := fields[field].(string)
	return value
}

// A pull request merges from Jidoka only when the forge says two things, whichever
// of the two knows. Its merge state is ready, and no rule of the base branch is
// unmet.
func TestAMergeFromJidokaNeedsTheBaseBranchsRulesMet(t *testing.T) {
	for _, test := range []struct {
		name string
		set  func(*fakegh.GitHub)
		want string
	}{
		{"a review is required", func(g *fakegh.GitHub) { g.SetReviewDecision("REVIEW_REQUIRED") }, "pull request #7 cannot merge yet"},
		{"changes are requested", func(g *fakegh.GitHub) { g.SetReviewDecision("CHANGES_REQUESTED") }, "pull request #7 cannot merge yet"},
		{"a required check runs", func(g *fakegh.GitHub) {
			g.SetRequiredChecks([]map[string]string{{"name": "ci", "bucket": "pending", "state": "IN_PROGRESS"}})
		}, "ci"},
		{"GitHub does not say", func(g *fakegh.GitHub) { g.FailOn("pr checks", "gh: Server Error (HTTP 502)") }, "try again"},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newFixture(t)
			job := f.handOver(t, "merge:rules", highRisk)
			test.set(f.github)
			_, err := f.mergePullRequest(t, job.Id)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("err = %v, want it to say %q", err, test.want)
			}
			if merged := f.github.Merged(); len(merged) != 0 {
				t.Fatalf("merged = %v", merged)
			}
		})
	}
}
