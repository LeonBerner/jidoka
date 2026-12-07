package jobstore

import (
	"fmt"
	"net/url"
	"strings"
)

// The places a job can come from, which the API and the UI call its source.
// A tracker's jobs take the tracker's name, such as linear, so a new tracker
// needs no new constant here.
const (
	// OriginWeb is the New job form in the web app.
	OriginWeb = "web"
	// OriginAPI is the run API or the job API, called with a token.
	OriginAPI = "api"
	// OriginMCP is a job started through the MCP endpoint.
	OriginMCP = "mcp"
	// OriginSchedule is an automation, on its schedule or run by hand.
	OriginSchedule = "schedule"
	// OriginTrigger is a child job started by a trigger step or on_merge.
	OriginTrigger = "trigger"
	// OriginEval is an eval job, which replays another job with a candidate
	// factory. It is also the job's source.
	OriginEval = "eval"
)

// fromTracker reports whether a job with this origin came from an issue tracker, which has
// the tracker's name for its origin.
func fromTracker(origin string) bool {
	switch origin {
	case OriginWeb, OriginAPI, OriginMCP, OriginSchedule, OriginTrigger, OriginEval, "":
		return false
	}
	return true
}

// webKeyPrefix starts the run API key of every job the New job form sends.
const webKeyPrefix = "run:ui-"

// originOf works out where a job came from when its request does not say,
// out of the job's intake and its request's key.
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

// GitHubIssueURL links to an issue on GitHub.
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
