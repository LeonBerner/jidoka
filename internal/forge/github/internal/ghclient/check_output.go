package ghclient

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/forge"
)

const maxLogBytes = 4 << 20

// actionsJobLink is the link of a check that is a GitHub Actions job. The job
// and its check run have the same ID.
var actionsJobLink = regexp.MustCompile(`^https://github\.com/([^/]+/[^/]+)/actions/runs/[0-9]+/job/([0-9]+)(?:[?#]|$)`)

// CheckOutput reads the annotations of the check with that name and link on a
// pull request's head. It adds the failed step's log of a GitHub Actions job,
// and what any other app's check says of itself. A commit status has no output.
func (c *Client) CheckOutput(ctx context.Context, repository string, number int, name, link string) (forge.CheckOutput, error) {
	var output forge.CheckOutput
	job := actionsJobLink.FindStringSubmatch(link)
	isJob := job != nil && strings.EqualFold(job[1], repository)
	var id string
	if isJob {
		id = job[2]
	} else {
		run, err := c.checkRun(ctx, repository, number, name, link)
		if err != nil {
			return output, err
		}
		id, output.Summary = fmt.Sprint(run.ID), run.summary()
	}
	var annotationsErr, logErr error
	output.Annotations, annotationsErr = c.annotations(ctx, repository, id)
	if isJob {
		logErr = c.readFailedStep(ctx, repository, id, &output)
	}
	output.Summary, output.Log = maskTokens(output.Summary), maskTokens(output.Log)
	for i := range output.Annotations {
		output.Annotations[i].Message = maskTokens(output.Annotations[i].Message)
	}
	err := errors.Join(annotationsErr, logErr)
	if err == nil && output.Empty() {
		err = forge.ErrNoCheckOutput
	}
	return output, err
}

// RerunJob runs the GitHub Actions job a check's link names again, at the
// same commit. A check that is no Actions job of repository is
// forge.ErrCannotRerun.
func (c *Client) RerunJob(ctx context.Context, repository, link string) error {
	job := actionsJobLink.FindStringSubmatch(link)
	if job == nil || !strings.EqualFold(job[1], repository) {
		return forge.ErrCannotRerun
	}
	return c.REST(ctx, repository, "run job again", http.MethodPost, fmt.Sprintf("repos/%s/actions/jobs/%s/rerun", repository, job[2]), nil, nil)
}

// maskTokens masks GitHub tokens of any length, which runnerv1's masker, made
// for every kind of text, does not.
func maskTokens(text string) string {
	return secretPattern.ReplaceAllString(text, runnerv1.SecretMask)
}

type checkRun struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	DetailsURL string `json:"details_url"`
	HTMLURL    string `json:"html_url"`
	Output     struct {
		Title   string `json:"title"`
		Summary string `json:"summary"`
		Text    string `json:"text"`
	} `json:"output"`
}

func (r checkRun) summary() string {
	parts := []string{r.Output.Title, r.Output.Summary, r.Output.Text}
	return strings.Join(slices.DeleteFunc(parts, func(part string) bool { return strings.TrimSpace(part) == "" }), "\n\n")
}

func (c *Client) checkRun(ctx context.Context, repository string, number int, name, link string) (checkRun, error) {
	pr, err := c.PullRequest(ctx, repository, number)
	if err != nil {
		return checkRun{}, err
	}
	var pages []struct {
		CheckRuns []checkRun `json:"check_runs"`
	}
	if err := c.pages(ctx, repository, "list check runs", fmt.Sprintf("repos/%s/commits/%s/check-runs", repository, pr.HeadRefOid), &pages); err != nil {
		return checkRun{}, err
	}
	for _, page := range pages {
		for _, run := range page.CheckRuns {
			if run.Name == name && (run.DetailsURL == link || run.HTMLURL == link) {
				return run, nil
			}
		}
	}
	return checkRun{}, forge.ErrNoCheckOutput
}

// maxAnnotationPages bounds the search for failures among a check's warnings.
const maxAnnotationPages = 10

func (c *Client) annotations(ctx context.Context, repository, checkRunID string) ([]forge.Annotation, error) {
	const pageSize = 100
	var annotations []forge.Annotation
	for page := 1; page <= maxAnnotationPages; page++ {
		var found []struct {
			Path    string `json:"path"`
			Line    int    `json:"start_line"`
			Level   string `json:"annotation_level"`
			Title   string `json:"title"`
			Message string `json:"message"`
		}
		endpoint := fmt.Sprintf("repos/%s/check-runs/%s/annotations?per_page=%d&page=%d", repository, checkRunID, pageSize, page)
		if err := c.REST(ctx, repository, "list annotations", http.MethodGet, endpoint, nil, &found); err != nil {
			return annotations, err
		}
		for _, each := range found {
			annotation := forge.Annotation{Path: each.Path, Line: each.Line, Level: forge.AnnotationLevel(each.Level), Message: each.Message}
			if each.Title != "" {
				annotation.Message = each.Title + ": " + each.Message
			}
			// GitHub Actions puts a message about no file on .github.
			if each.Path == ".github" {
				annotation.Path, annotation.Line = "", 0
			}
			annotations = append(annotations, annotation)
		}
		if len(found) < pageSize {
			break
		}
	}
	return annotations, nil
}

type jobStep struct {
	Name        string    `json:"name"`
	Conclusion  string    `json:"conclusion"`
	StartedAt   time.Time `json:"started_at"`
	CompletedAt time.Time `json:"completed_at"`
}

func (c *Client) readFailedStep(ctx context.Context, repository, jobID string, output *forge.CheckOutput) error {
	var job struct {
		Steps []jobStep `json:"steps"`
	}
	endpoint := fmt.Sprintf("repos/%s/actions/jobs/%s", repository, jobID)
	if err := c.REST(ctx, repository, "read job", http.MethodGet, endpoint, nil, &job); err != nil {
		return err
	}
	log, truncated, err := c.jobLog(ctx, repository, endpoint+"/logs")
	if err != nil {
		return err
	}
	output.Log, output.Truncated = log, truncated
	for _, conclusion := range []string{"failure", "timed_out", "cancelled"} {
		at := slices.IndexFunc(job.Steps, func(step jobStep) bool { return step.Conclusion == conclusion })
		if at < 0 {
			continue
		}
		if lines := stepLines(log, job.Steps, at); lines != "" {
			// A step's first lines are missing only when the log starts in it.
			output.Step, output.Log, output.Truncated = job.Steps[at].Name, lines, truncated && strings.HasPrefix(log, lines)
		}
		break
	}
	return nil
}

// tailBuffer keeps the last maxLogBytes written to it. The buffer is not
// embedded, because io.Copy would then write through its ReadFrom.
type tailBuffer struct {
	kept bytes.Buffer
	cut  bool
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	n, err := b.kept.Write(p)
	if extra := b.kept.Len() - maxLogBytes; extra > 0 {
		b.kept.Next(extra)
		b.cut = true
	}
	return n, err
}

// jobLog reads the end of a job's log, and whether its start was cut off.
func (c *Client) jobLog(ctx context.Context, repository, endpoint string) (string, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	read := func(flags ...string) (*tailBuffer, error) {
		var stdout tailBuffer
		err := c.runInto(ctx, repository, "read job log", nil, &stdout, append([]string{"api", "--method", http.MethodGet, endpoint}, flags...)...)
		return &stdout, err
	}
	// gh refuses to print a log with colors without this flag. A gh from before
	// that does not know the flag.
	log, err := read("--allow-escape-sequences")
	var failure *Error
	if errors.As(err, &failure) && strings.Contains(failure.Detail, "unknown flag") {
		log, err = read()
	}
	if err != nil {
		return "", false, err
	}
	text := log.kept.String()
	if log.cut {
		_, text, _ = strings.Cut(text, "\n")
	}
	return strings.TrimPrefix(text, "\ufeff"), log.cut, nil
}

// stepLines is the part of a job's log that the step at failed printed, or empty
// when no line is from its time. The log does not say which step a line is from,
// and GitHub tells a step's times to the second, so the seconds a step shares
// with its neighbors are cut where the runner starts a step or the cleanup. A
// script can print such a line too, so when in doubt a neighbor's lines stay.
func stepLines(log string, steps []jobStep, failed int) string {
	step := steps[failed]
	// Each step that started in the same second before this one has a line that
	// starts it. The job's setup has none.
	before := 0
	for _, each := range steps[:failed] {
		if each.StartedAt.Equal(step.StartedAt) && each.Conclusion != "skipped" && each.Name != "Set up job" {
			before++
		}
	}
	lines := strings.SplitAfter(log, "\n")
	start, end := -1, len(lines)
	begun, hasError := false, false
	for i, line := range lines {
		stamp, text, _ := strings.Cut(line, " ")
		at, err := time.Parse(time.RFC3339Nano, stamp)
		if err != nil || at.Before(step.StartedAt) {
			continue
		}
		if !at.Before(step.CompletedAt.Add(time.Second)) {
			end = i
			break
		}
		if start < 0 {
			start = i
		}
		startsStep := strings.HasPrefix(text, "##[group]Run ")
		if startsStep && !begun && at.Before(step.StartedAt.Add(time.Second)) {
			if before == 0 {
				start, begun, hasError = i, true, false
			}
			before--
			continue
		}
		// A step that fails ends with an error.
		if hasError && !at.Before(step.CompletedAt) && (startsStep || strings.HasPrefix(text, "Post job cleanup.")) {
			end = i
			break
		}
		if strings.HasPrefix(text, "##[error]") && !at.Before(step.CompletedAt.Add(-time.Second)) {
			hasError = true
		}
	}
	if start < 0 {
		return ""
	}
	return strings.Join(lines[start:end], "")
}
