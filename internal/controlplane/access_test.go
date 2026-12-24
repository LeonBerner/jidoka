package controlplane_test

import (
	"maps"
	"net/http"
	"strings"
	"testing"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/controlplane/planetest"
	"github.com/LeonBerner/jidoka/internal/fakegh"
	"github.com/LeonBerner/jidoka/internal/identity"
)

func TestEveryMethodDeclaresItsForgePermission(t *testing.T) {
	for _, method := range planetest.Methods() {
		if planetest.ForgePermissionOf(method) == jidokav1.ForgePermission_FORGE_PERMISSION_UNSPECIFIED {
			t.Errorf("%s has no (jidoka.v1.forge_permission) option", method.FullName())
		}
	}
}

type writeAnswer struct {
	name         string
	repository   string
	set          func(*place)
	code, reason string
	hidden       string
}

var forgeSays = []writeAnswer{
	{"who may write", planetest.Repository, func(at *place) { at.GitHub.SetPermission(2, "write") }, "", "", ""},
	{"who may only read", planetest.Repository, func(at *place) { at.GitHub.SetPermission(2, "read") }, "permission_denied", "dev may only read it on GitHub, and this needs write access", ""},
	{"who may not read", planetest.Repository, func(at *place) { at.GitHub.SetPermission(2, "none") }, "permission_denied", "dev has no access to it on GitHub", "not_found"},
	{"who has no account there", elsewhereRepo, func(at *place) { at.GitHub.SetPermission(2, "write") }, "permission_denied", "dev has no linked account on forgejo.test", "not_found"},
	{"the forge does not answer about", planetest.Repository, func(at *place) {
		at.GitHub.SetPermission(2, "write")
		at.GitHub.FailOn("permission", "gh: Server Error (HTTP 502)")
	}, "unavailable", "GitHub did not say what dev may do there", "unavailable"},
}

const createJob = "jidoka.v1.JobService.CreateJob"

var writeCalls = map[string]func(*testing.T, *place) map[string]any{
	createJob: func(t *testing.T, at *place) map[string]any {
		return map[string]any{"key": "new", "pipeline": "default", "repository": at.repository, "prompt": "Do it"}
	},
	"jidoka.v1.JobService.RerunJob": func(t *testing.T, at *place) map[string]any {
		job, _ := at.failed(t)
		return map[string]any{"jobId": job.Id}
	},
	"jidoka.v1.JobService.ForkJob": func(t *testing.T, at *place) map[string]any {
		return map[string]any{"key": "fork", "jobId": at.changed(t, false).Id}
	},
	"jidoka.v1.JobService.ReplyJob": func(t *testing.T, at *place) map[string]any {
		job, _ := at.failed(t)
		return map[string]any{"jobId": job.Id, "message": "Try again"}
	},
	"jidoka.v1.JobService.ApproveGate": func(t *testing.T, at *place) map[string]any { return map[string]any{"jobId": at.waiting(t).Id} },
	"jidoka.v1.JobService.DenyGate":    func(t *testing.T, at *place) map[string]any { return map[string]any{"jobId": at.waiting(t).Id} },
	"jidoka.v1.JobService.SendBackGate": func(t *testing.T, at *place) map[string]any {
		return map[string]any{"jobId": at.waiting(t).Id, "message": "Use the helper."}
	},
	"jidoka.v1.JobService.MergePullRequest": func(t *testing.T, at *place) map[string]any {
		return map[string]any{"jobId": at.heldByItsMergeGate(t).Id}
	},
	"jidoka.v1.AutomationService.CreateAutomation": func(t *testing.T, at *place) map[string]any {
		return map[string]any{"name": "nightly", "spec": map[string]any{"repository": at.repository, "pipeline": "default", "prompt": "Look"}}
	},
	"jidoka.v1.AutomationService.UpdateAutomation": func(t *testing.T, at *place) map[string]any {
		at.saveAutomation(t)
		return map[string]any{"name": "nightly", "spec": map[string]any{"repository": at.repository, "pipeline": "default", "prompt": "Look again"}}
	},
	"jidoka.v1.AutomationService.RunAutomation": func(t *testing.T, at *place) map[string]any {
		at.saveAutomation(t)
		return map[string]any{"name": "nightly"}
	},
}

func TestEveryWriteIsTestedWithoutWriteAccessOnTheForge(t *testing.T) {
	for _, method := range planetest.Methods() {
		name := string(method.FullName())
		writes := planetest.ForgePermissionOf(method) == jidokav1.ForgePermission_FORGE_PERMISSION_WRITE
		if !writes && writeCalls[name] != nil {
			t.Errorf("%s writes, but does not declare it", name)
		}
		if writes && writeCalls[name] == nil && planetest.AccessOf(method) != jidokav1.Access_ACCESS_ADMIN {
			t.Errorf("%s needs write access on the forge, and no test calls it without", name)
		}
	}
}

func TestAMemberWhoMayWriteOnTheForgeWrites(t *testing.T)          { checkWrites(t, forgeSays[0]) }
func TestAMemberWhoMayOnlyReadOnTheForgeDoesNotWrite(t *testing.T) { checkWrites(t, forgeSays[1]) }
func TestAMemberWhoMayNotReadOnTheForgeDoesNotWrite(t *testing.T)  { checkWrites(t, forgeSays[2]) }
func TestAMemberWithNoAccountOnTheForgeDoesNotWrite(t *testing.T)  { checkWrites(t, forgeSays[3]) }
func TestNoMemberWritesWhileTheForgeDoesNotAnswer(t *testing.T)    { checkWrites(t, forgeSays[4]) }

func checkWrites(t *testing.T, says writeAnswer) {
	for _, method := range planetest.Methods() {
		setUp := writeCalls[string(method.FullName())]
		if setUp == nil {
			continue
		}
		t.Run(string(method.Name()), func(t *testing.T) {
			at := newPlace(t, says.repository)
			body := setUp(t, at)
			says.set(at)
			if says.hidden != "" && !strings.HasPrefix(string(method.Name()), "Create") {
				at.checkHiddenWrite(t, planetest.PathOf(method), at.Member.Client, body, says.hidden, says.reason)
				return
			}
			at.checkWrite(t, planetest.PathOf(method), at.Member.Client, body, says.code, says.reason)
		})
	}
}

func TestATokenWritesAsWhoeverMadeIt(t *testing.T) {
	const path = "/api/jidoka.v1.JobService/CreateJob"
	for _, says := range forgeSays {
		t.Run("a token of a member "+says.name, func(t *testing.T) {
			at := newPlace(t, says.repository)
			token := at.TokenOf(t, at.Member, identity.ScopeRun)
			says.set(at)
			at.checkWrite(t, path, token, writeCalls[createJob](t, at), says.code, says.reason)
		})
	}
	t.Run("a token made on the host", func(t *testing.T) {
		at := newPlace(t, planetest.Repository)
		at.GitHub.FailOn("permission", "gh: Server Error (HTTP 502)")
		at.checkWrite(t, path, at.HostToken(t, "ci", identity.ScopeRun), writeCalls[createJob](t, at), "", "")
	})
	t.Run("an admin", func(t *testing.T) {
		at := newPlace(t, planetest.Repository)
		at.GitHub.FailOn("permission", "gh: Server Error (HTTP 502)")
		at.checkWrite(t, path, at.Admin.Client, writeCalls[createJob](t, at), "", "")
	})
}

const writeRefused = "forge.write.refused"

func (at *place) checkWrite(t *testing.T, path string, caller *planetest.Client, body map[string]any, code, reason string) {
	t.Helper()
	merged, jobs := at.merges(), at.countJobs(t)
	at.Log.Forget()
	answer := caller.Post(t, path, body)
	refusals := at.Log.Audit(writeRefused)
	if code == "" {
		if answer.Status != http.StatusOK || len(refusals) != 0 {
			t.Fatalf("%s = %d: %s, want it let through; audit = %+v", path, answer.Status, answer.Body, refusals)
		}
		return
	}
	if got := answer.Field("code"); got != code {
		t.Fatalf("%s = %d: %s, want %s", path, answer.Status, answer.Body, code)
	}
	if message := answer.Field("message"); !strings.Contains(message, reason) || !strings.Contains(message, "Jidoka will not ") {
		t.Fatalf("message = %q, want it to say %q", message, reason)
	}
	if len(refusals) == 0 || refusals[0].Outcome != "denied" || !strings.Contains(refusals[0].Reason, reason) {
		t.Fatalf("audit = %+v, want the refusal and its reason", refusals)
	}
	at.checkNothingHappened(t, merged, jobs)
}

func (at *place) checkHiddenWrite(t *testing.T, path string, caller *planetest.Client, body map[string]any, code, reason string) {
	t.Helper()
	merged, jobs := at.merges(), at.countJobs(t)
	at.Log.Forget()
	answer := caller.Post(t, path, body)
	if got := answer.Field("code"); got != code || strings.Contains(answer.Body, at.repository) || strings.Contains(answer.Body, "GitHub") || strings.Contains(answer.Body, elsewhere) {
		t.Fatalf("%s = %d: %s, want %s and nothing of the repository", path, answer.Status, answer.Body, code)
	}
	if refusals := at.Log.Audit(writeRefused); len(refusals) != 1 || refusals[0].Repo != at.repository || !strings.Contains(refusals[0].Reason, reason) {
		t.Fatalf("audit = %+v, want one refusal with the repository and %q", refusals, reason)
	}
	at.checkNothingHappened(t, merged, jobs)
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
	nothing := caller.Post(t, path, missing)
	if want := strings.ReplaceAll(nothing.Body, "missing", id); answer.Status != nothing.Status || answer.Body != want {
		t.Fatalf("%s = %d: %s, want what one that does not exist gets, %d: %s", path, answer.Status, answer.Body, nothing.Status, want)
	}
}

func (at *place) checkNothingHappened(t *testing.T, merged, jobs int) {
	t.Helper()
	if at.merges() != merged {
		t.Fatal("a refused call merged a pull request")
	}
	if at.countJobs(t) != jobs {
		t.Fatal("a refused call started a job")
	}
}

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
			at := newPlace(t, planetest.Repository)
			job := at.heldByItsMergeGate(t)
			test.set(at.GitHub)
			_, err := planetest.Call(t, at.Operator.Jobs.MergePullRequest, &jidokav1.MergePullRequestRequest{JobId: job.Id})
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("err = %v, want it to say %q", err, test.want)
			}
			if merged := at.GitHub.Merged(); len(merged) != 0 {
				t.Fatalf("merged = %v", merged)
			}
		})
	}
}
