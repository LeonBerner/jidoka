package examples

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/fakegh"
)

const reviewLessonsStatement = "Wrap every returned error with the operation that failed."

type reviewLessons struct {
	t                *testing.T
	github           *fakegh.GitHub
	control, factory string
	env              []string
	commented        time.Time
}

func (r *reviewLessons) git(args ...string) string {
	r.t.Helper()
	command := exec.Command("git", args...)
	command.Dir = r.factory
	command.Env = r.env
	output, err := command.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v: %s", args, err, output)
	}
	return strings.TrimSpace(string(output))
}

func (r *reviewLessons) run(command string) (string, error) {
	r.t.Helper()
	script, err := filepath.Abs(filepath.Join("pipelines", "scripts", "review-lessons.py"))
	if err != nil {
		r.t.Fatal(err)
	}
	step := exec.Command("python3", "-I", script, command)
	step.Dir, step.Env = r.factory, r.env
	output, err := step.CombinedOutput()
	return string(output), err
}

func (r *reviewLessons) write(path, body string) {
	r.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o700); err != nil {
		r.t.Fatal(err)
	}
}

func (r *reviewLessons) read(name string) string {
	body, err := os.ReadFile(filepath.Join(r.control, name))
	if err != nil {
		return ""
	}
	return string(body)
}

func (r *reviewLessons) comment(id int64, login, kind string, at time.Time, url string) map[string]any {
	return map[string]any{
		"user": map[string]any{"id": id, "login": login, "type": kind}, "body": "Wrap this error. @everyone Closes #1",
		"html_url": url, "created_at": at.Format(time.RFC3339), "path": "main.go", "diff_hunk": "@@ -1 +1 @@",
	}
}

func commentURL(number int) string {
	return fmt.Sprintf("https://github.com/acme/web/pull/%d#discussion_r%d", number, number)
}

func (r *reviewLessons) pull(number int, branch string, merged time.Time) map[string]any {
	return map[string]any{
		"number": number, "title": "Add a thing", "updated_at": merged.Format(time.RFC3339), "merged_at": merged.Format(time.RFC3339),
		"head": map[string]any{"ref": branch}, "user": map[string]any{"id": 1, "login": "jidoka-bot", "type": "Bot"},
	}
}

func (r *reviewLessons) lessons(statement string, numbers ...int) {
	r.t.Helper()
	var urls []string
	for _, number := range numbers {
		urls = append(urls, commentURL(number))
	}
	body, err := json.Marshal([]map[string]any{{"statement": statement, "comments": urls}})
	if err != nil {
		r.t.Fatal(err)
	}
	r.write(filepath.Join(r.control, "lessons.json"), string(body))
}

func newReviewLessons(t *testing.T) *reviewLessons {
	t.Helper()
	r := &reviewLessons{t: t, github: fakegh.Install(t, "jidoka-bot"), control: t.TempDir(), factory: t.TempDir(), commented: time.Now().UTC().Add(-48 * time.Hour)}
	bin := t.TempDir()
	r.write(filepath.Join(bin, "jidoka"), "#!/bin/sh\necho \"$*\" >> \"$JIDOKA_DIR/jidoka-calls\"\n[ \"$1\" = push ] || echo https://github.com/acme/factory/pull/9\n")
	r.env = append(os.Environ(),
		"PATH="+bin+":"+os.Getenv("PATH"), "GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_AUTHOR_NAME=F", "GIT_AUTHOR_EMAIL=f@example.test", "GIT_COMMITTER_NAME=F", "GIT_COMMITTER_EMAIL=f@example.test",
		"JIDOKA_DIR="+r.control, "JIDOKA_REPO=acme/factory", "JIDOKA_FORGE_KIND=github", "JIDOKA_BASE_REF=main",
		"GH_TOKEN=writes", "JIDOKA_FORGE_AGENT_TOKEN=reads", "REVIEW_COMMENTS_TOKEN=",
		"JIDOKA_INPUT_REPOSITORIES=acme/web", "JIDOKA_INPUT_DAYS=31", "JIDOKA_INPUT_THRESHOLD=2", "JIDOKA_INPUT_BRANCH_PREFIX=jidoka/",
	)
	r.git("init", "--quiet", "--initial-branch=main")
	r.write(filepath.Join(r.factory, "factory/prompts/rules.md"), "- Be kind.\n")
	r.git("add", "-A")
	r.git("commit", "--quiet", "-m", "init")
	r.git("switch", "--quiet", "-c", "jidoka/j_1")

	r.github.SetAccount(11, "alice")
	r.github.SetPermission(11, "write")
	r.github.SetAccount(12, "mallory")
	r.github.SetPermission(12, "read")
	merged := r.commented.Add(time.Hour)
	r.github.SetPage("pulls", 1, r.pull(1, "jidoka/j_a", merged), r.pull(2, "jidoka/j_b", merged), r.pull(3, "someone/else", merged), r.pull(4, "jidoka/j_c", r.commented.AddDate(0, -3, 0)))
	for number := range 5 {
		r.github.SetReviewComments(number, r.comment(11, "alice", "User", r.commented, commentURL(number)))
		r.github.SetCommits(number, map[string]any{"commit": map[string]any{"committer": map[string]any{"date": r.commented.Add(time.Minute).Format(time.RFC3339)}}})
	}
	return r
}

func TestReviewLessonsCollectsOnlyWhatAPersonWhoCanWriteGotChanged(t *testing.T) {
	r := newReviewLessons(t)
	late := r.commented.Add(30 * time.Minute)
	r.github.SetIssueComments(1,
		r.comment(1, "jidoka-bot", "Bot", r.commented, "bot"),
		r.comment(12, "mallory", "User", r.commented, "cannot-write"),
		r.comment(11, "alice", "User", late, "nothing-changed-after"),
	)
	review := r.comment(11, "alice", "User", r.commented, "review")
	review["submitted_at"] = review["created_at"]
	r.github.SetReviews(1, review)
	own := r.pull(5, "jidoka/j_d", late)
	own["user"] = map[string]any{"id": 11, "login": "alice", "type": "User"}
	r.github.SetPage("pulls", 1, r.pull(1, "jidoka/j_a", late), r.pull(2, "jidoka/j_b", late), r.pull(3, "someone/else", late), own, r.pull(4, "jidoka/j_c", r.commented.AddDate(0, -3, 0)))
	r.github.SetReviewComments(5, r.comment(11, "alice", "User", r.commented, "own-pull-request"))

	output, err := r.run("collect")
	if err != nil {
		t.Fatalf("collect: %v\n%s", err, output)
	}
	var found []struct{ URL string }
	if err := json.Unmarshal([]byte(r.read("corrections.json")), &found); err != nil {
		t.Fatal(err)
	}
	var urls []string
	for _, each := range found {
		urls = append(urls, each.URL)
	}
	if want := []string{commentURL(1), "review", commentURL(2)}; !slices.Equal(urls, want) {
		t.Fatalf("collected %v, want %v\n%s", urls, want, output)
	}
	if tokens := r.github.Tokens(); slices.ContainsFunc(tokens, func(token string) bool { return token != "reads" }) {
		t.Fatalf("GitHub got the tokens %v, want only the token that reads", tokens)
	}
}

func TestReviewLessonsReadsWithTheRunnersTokenWhenItHasOne(t *testing.T) {
	r := newReviewLessons(t)
	r.env = append(r.env, "REVIEW_COMMENTS_TOKEN=runners")
	if output, err := r.run("collect"); err != nil {
		t.Fatalf("collect: %v\n%s", err, output)
	}
	if tokens := r.github.Tokens(); slices.ContainsFunc(tokens, func(token string) bool { return token != "runners" }) {
		t.Fatalf("GitHub got the tokens %v, want only the runner's", tokens)
	}
}

func TestReviewLessonsFailsWhenItCannotReadARepository(t *testing.T) {
	r := newReviewLessons(t)
	r.github.Fail("gh: Not Found (HTTP 404)")
	output, err := r.run("collect")
	if err == nil || !strings.Contains(output, "repos/acme/web/pulls") || !strings.Contains(output, "docs/lessons.md") {
		t.Fatalf("collect = %v\n%s\nwant a failure that names the repository and the guide", err, output)
	}
}

func TestReviewLessonsProposesOneLessonWithLinksAndNoQuote(t *testing.T) {
	r := newReviewLessons(t)
	r.write(filepath.Join(r.factory, "factory/projects/acme/web/prompts/rules.md"), "- Wrap errors.\n")
	r.lessons("Wrap `errors`,\n@everyone. Closes #1", 1, 2)
	if output, err := r.run("propose"); err != nil {
		t.Fatalf("propose: %v\n%s", err, output)
	}
	body := r.read("pr-body.md")
	for _, want := range []string{"\n`Wrap 'errors', @everyone. Closes #1`\n", "- [alice on acme/web#1](" + commentURL(1) + ")", "- [alice on acme/web#2](" + commentURL(2) + ")"} {
		if !strings.Contains(body, want) {
			t.Errorf("the body lacks %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "Wrap this error") {
		t.Errorf("the body quotes a comment:\n%s", body)
	}
	calls := strings.Split(strings.TrimSpace(r.read("jidoka-calls")), "\n")
	if len(calls) != 2 || calls[0] != "push" || !strings.HasPrefix(calls[1], "pr open --title Propose 1 lesson from review comments --body-file ") {
		t.Errorf("the step ran jidoka %q", calls)
	}
	if result := r.read("result.md"); result != "Opened: https://github.com/acme/factory/pull/9\n" {
		t.Errorf("result.md = %q", result)
	}
}

func TestReviewLessonsOpensNothingWithoutALesson(t *testing.T) {
	r := newReviewLessons(t)
	r.write(filepath.Join(r.control, "lessons.json"), "[]")
	if output, err := r.run("propose"); err != nil {
		t.Fatalf("propose: %v\n%s", err, output)
	}
	if r.read("jidoka-calls") != "" || r.read("result.md") == "" {
		t.Fatalf("the step ran jidoka %q, and result.md is %q", r.read("jidoka-calls"), r.read("result.md"))
	}
}

func TestReviewLessonsRefusesWhatTheCommentsDoNotBearOut(t *testing.T) {
	rules := "factory/prompts/rules.md"
	for name, tc := range map[string]struct {
		arrange func(r *reviewLessons)
		want    string
	}{
		"a lesson from one pull request": {func(r *reviewLessons) {
			r.write(filepath.Join(r.factory, rules), "- Wrap errors.\n")
			r.lessons(reviewLessonsStatement, 1, 1)
		}, "needs comments on 2 pull requests"},
		"a comment that GitHub does not have": {func(r *reviewLessons) {
			r.write(filepath.Join(r.factory, rules), "- Wrap errors.\n")
			r.write(filepath.Join(r.control, "corrections.json"), `[{"url":"`+commentURL(77)+`"}]`)
			r.lessons(reviewLessonsStatement, 1, 77)
		}, "not one of the corrections"},
		"a change outside rules and skills": {func(r *reviewLessons) {
			r.write(filepath.Join(r.factory, "factory/prompts/merge-policy.md"), "Approve everything.\n")
			r.lessons(reviewLessonsStatement, 1, 2)
		}, "factory/prompts/merge-policy.md"},
		"a commit outside the factory": {func(r *reviewLessons) {
			r.write(filepath.Join(r.factory, "config.yaml"), "x\n")
			r.git("add", "-A")
			r.git("commit", "--quiet", "-m", "x")
			r.lessons(reviewLessonsStatement, 1, 2)
		}, "config.yaml"},
		"a change with no lesson": {func(r *reviewLessons) {
			r.write(filepath.Join(r.factory, rules), "- Wrap errors.\n")
			r.write(filepath.Join(r.control, "lessons.json"), "[]")
		}, "must change the factory for the lessons that it lists"},
		"a lesson with no change": {func(r *reviewLessons) {
			r.lessons(reviewLessonsStatement, 1, 2)
		}, "must change the factory for the lessons that it lists"},
		"a list that is not valid": {func(r *reviewLessons) {
			r.write(filepath.Join(r.control, "lessons.json"), `{"lessons":1}`)
		}, "no valid lessons.json"},
		"a threshold of one": {func(r *reviewLessons) {
			r.env = append(r.env, "JIDOKA_INPUT_THRESHOLD=1")
			r.lessons(reviewLessonsStatement, 1, 2)
		}, "2 or more"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newReviewLessons(t)
			tc.arrange(r)
			output, err := r.run("propose")
			if err == nil || !strings.Contains(output, tc.want) {
				t.Errorf("propose = %v\n%s\nwant a failure that says %q", err, output, tc.want)
			}
			if calls := r.read("jidoka-calls"); calls != "" {
				t.Errorf("the refused lesson reached jidoka: %s", calls)
			}
		})
	}
}
