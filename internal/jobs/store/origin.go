package jobstore

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	eventsv1 "github.com/LeonBerner/jidoka/api/events/v1"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/record"
)

const webKeyPrefix = "run:ui-"

func originOf(intake, requestKey string) string {
	switch {
	case strings.HasPrefix(intake, sourceSchedulePrefix):
		return record.OriginSchedule
	case intake == "run" && strings.HasPrefix(requestKey, webKeyPrefix):
		return record.OriginWeb
	case intake == "run", intake == "api", intake == "":
		return record.OriginAPI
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

// SourceURL returns link if it is an absolute http or https URL, and empty
// otherwise, so a link the UI shows can never run script.
func SourceURL(link string) string {
	parsed, err := url.Parse(strings.TrimSpace(link))
	if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" {
		return ""
	}
	return parsed.String()
}
