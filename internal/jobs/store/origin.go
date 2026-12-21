package jobstore

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	eventsv1 "github.com/LeonBerner/jidoka/api/events/v1"
	"github.com/LeonBerner/jidoka/internal/jobs"
)

// A tracker's jobs take the tracker's name as their origin, such as linear, so
// a new tracker needs no new constant here.
const (
	OriginWeb      = "web"
	OriginAPI      = "api"
	OriginMCP      = "mcp"
	OriginSchedule = "schedule"
	OriginTrigger  = "trigger"
	// OriginEval is also the job's source.
	OriginEval = "eval"
)

func fromTracker(origin string) bool {
	switch origin {
	case OriginWeb, OriginAPI, OriginMCP, OriginSchedule, OriginTrigger, OriginEval, "":
		return false
	}
	return true
}

const webKeyPrefix = "run:ui-"

func originOf(intake, requestKey string) string {
	switch {
	case strings.HasPrefix(intake, sourceSchedulePrefix):
		return OriginSchedule
	case intake == "run" && strings.HasPrefix(requestKey, webKeyPrefix):
		return OriginWeb
	case intake == "run", intake == "api", intake == "":
		return OriginAPI
	default:
		return intake
	}
}

// The job may act for someone else than StartedBy by now.
func (s *Store) StartedBy(ctx context.Context, jobID string) (jobs.ActsFor, error) {
	first, err := s.EventsAfter(ctx, jobID, 0, 1)
	if err != nil {
		return "", err
	}
	if len(first) == 0 || first[0].Type != eventsv1.JobCreated {
		return "", nil
	}
	var created eventsv1.Created
	if err := json.Unmarshal(first[0].Body, &created); err != nil {
		return "", fmt.Errorf("event 1 of job %s: %w", jobID, err)
	}
	return jobs.ActsFor(created.ActsFor), nil
}

// StartedFrom is how a job was started, as it reads after who started it.
func (j Job) StartedFrom() string {
	switch j.Origin {
	case OriginWeb:
		return "from the web app"
	case OriginMCP:
		return "through MCP"
	case OriginSchedule:
		return "with an automation"
	case OriginTrigger:
		return "through job " + j.ParentJobID
	}
	if fromTracker(j.Origin) {
		return "from an issue"
	}
	return "through the API"
}

func GitHubIssueURL(repo string, issue int) string {
	return fmt.Sprintf("https://github.com/%s/issues/%d", repo, issue)
}

// SourceURL returns link if it is an absolute http or https URL, and empty
// otherwise, so a link the UI shows can never run script.
func SourceURL(link string) string {
	parsed, err := url.Parse(strings.TrimSpace(link))
	if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" {
		return ""
	}
	return parsed.String()
}
