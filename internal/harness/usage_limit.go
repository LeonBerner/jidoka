package harness

import (
	"regexp"
	"strconv"
	"strings"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// limitProbe is when to try again after a usage limit whose harness said no
// time that parses.
const limitProbe = 15 * time.Minute

// claudeLimit is the usage limit a rate_limit_event reports, or nil when the
// event does not stop the agent. The event does not stop the agent in these
// cases:
//   - It is within the limit.
//   - The account goes on at overage.
//   - The included usage is gone until someone buys credits, which no wait
//     brings back.
func claudeLimit(e event, now time.Time) *runnerv1.UsageLimit {
	info := e.RateLimit
	if info.Status != "rejected" || info.IsUsingOverage || info.ErrorCode == "credits_required" {
		return nil
	}
	resets := time.Unix(info.ResetsAt, 0).UTC()
	if info.ResetsAt <= 0 || !resets.After(now) {
		return nil
	}
	return &runnerv1.UsageLimit{Harness: "claude", Kind: info.Type, ResetsAt: resets, Source: runnerv1.LimitFromEvent}
}

// hitLimit finds the sentence each harness writes when a usage limit stops
// it. Claude Code writes "You've hit your session limit · resets 3:45pm", or
// weekly, Opus or Sonnet in place of session. Codex writes
// "You've hit your usage limit", and later "Try again at 3:04 PM". A spend
// cap or a workspace out of credits says otherwise, and does not reset by
// itself.
var hitLimit = regexp.MustCompile(`(?i)hit your (?:[\w.-]+ )?limit`)

var (
	// Codex writes a reset later today as "3:04 PM" and a later day as
	// "Dec 14th, 2026 3:04 PM". It writes both in the machine's zone, which it
	// does not name.
	codexTryAgain = regexp.MustCompile(`(?i)try again at ([^.]+)\.`)
	ordinal       = regexp.MustCompile(`\b(\d{1,2})(?:st|nd|rd|th),`)
	// Claude Code writes "resets 3:45pm", or "resets Mon 12:00am" for a later day.
	claudeResets = regexp.MustCompile(`(?i)resets (?:(mon|tue|wed|thu|fri|sat|sun)[a-z]* )?(\d{1,2})(?::(\d{2}))?\s?(am|pm)`)
)

// limitInText is the usage limit the harness's message text reports, or nil
// when it reports none. The time it gives is in zone, the runner's own, and
// without a time that parses the limit resets limitProbe from now.
func limitInText(harness, text string, now time.Time, zone *time.Location) *runnerv1.UsageLimit {
	if !hitLimit.MatchString(text) {
		return nil
	}
	limit := &runnerv1.UsageLimit{Harness: harness, ResetsAt: now.Add(limitProbe).UTC(), Source: runnerv1.LimitFromProbe}
	if at, ok := codexReset(text, now.In(zone)); ok {
		limit.ResetsAt, limit.Source = at.UTC(), runnerv1.LimitFromMessage
	} else if at, ok := claudeReset(text, now.In(zone)); ok {
		limit.ResetsAt, limit.Source = at.UTC(), runnerv1.LimitFromMessage
	}
	return limit
}

func codexReset(text string, now time.Time) (time.Time, bool) {
	match := codexTryAgain.FindStringSubmatch(text)
	if match == nil {
		return time.Time{}, false
	}
	written := strings.TrimSpace(ordinal.ReplaceAllString(match[1], "$1,"))
	if at, err := time.ParseInLocation("Jan 2, 2006 3:04 PM", written, now.Location()); err == nil {
		return at, at.After(now)
	}
	clock, err := time.ParseInLocation("3:04 PM", written, now.Location())
	if err != nil {
		return time.Time{}, false
	}
	return nextClock(now, -1, clock.Hour(), clock.Minute()), true
}

func claudeReset(text string, now time.Time) (time.Time, bool) {
	match := claudeResets.FindStringSubmatch(text)
	if match == nil {
		return time.Time{}, false
	}
	hour, _ := strconv.Atoi(match[2])
	minute := 0
	if match[3] != "" {
		minute, _ = strconv.Atoi(match[3])
	}
	if hour < 1 || hour > 12 || minute > 59 {
		return time.Time{}, false
	}
	hour %= 12
	if strings.EqualFold(match[4], "pm") {
		hour += 12
	}
	weekday := -1
	if match[1] != "" {
		weekday = strings.Index("montuewedthufrisatsun", strings.ToLower(match[1])) / 3
		weekday = (weekday + 1) % 7 // time.Monday is 1, time.Sunday 0
	}
	return nextClock(now, weekday, hour, minute), true
}

// nextClock is the first time after now that the clock shows hour:minute, on
// weekday when it is not -1.
func nextClock(now time.Time, weekday, hour, minute int) time.Time {
	at := time.Date(now.Year(), now.Month(), now.Day(), hour, minute, 0, 0, now.Location())
	for !at.After(now) || weekday >= 0 && int(at.Weekday()) != weekday {
		at = at.AddDate(0, 0, 1)
	}
	return at
}
