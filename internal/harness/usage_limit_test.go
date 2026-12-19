package harness

import (
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// The Claude streams hold resetsAt as Unix seconds: 1796648400 is
// 2026-12-07 13:00 UTC, four hours after clockStart.
const claudeResetsAt = 1796648400

func TestAClaudeRejectionStopsTheAgentUntilItResets(t *testing.T) {
	rejected := `{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","resetsAt":%d,"rateLimitType":"five_hour"%s}}`
	failed := `{"type":"result","subtype":"error_during_execution","is_error":true,"num_turns":1,"usage":{"input_tokens":3,"output_tokens":4}}`
	empty := `{"type":"result","subtype":"success","is_error":false,"result":"","num_turns":1}`
	tool := `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"ls"}}]}}`
	done := `{"type":"result","subtype":"success","is_error":false,"result":"Done.","num_turns":2}`
	limit := &runnerv1.UsageLimit{Harness: "claude", Kind: "five_hour", ResetsAt: time.Unix(claudeResetsAt, 0).UTC(), Source: runnerv1.LimitFromEvent}
	for _, test := range []struct {
		name  string
		lines []string
		want  *runnerv1.UsageLimit
	}{
		{"rejected", []string{fmt.Sprintf(rejected, claudeResetsAt, ""), failed}, limit},
		// claude -p can exit 0 with an empty result when the limit stops it.
		{"rejected with an empty result", []string{fmt.Sprintf(rejected, claudeResetsAt, ""), empty}, limit},
		{"resets in the past", []string{fmt.Sprintf(rejected, clockStart.Add(-time.Minute).Unix(), ""), failed}, nil},
		{"no reset time", []string{fmt.Sprintf(rejected, 0, ""), failed}, nil},
		{"credits required", []string{fmt.Sprintf(rejected, claudeResetsAt, `,"errorCode":"credits_required"`), failed}, nil},
		{"on overage", []string{fmt.Sprintf(rejected, claudeResetsAt, `,"isUsingOverage":true`), done}, nil},
		{"the agent went on", []string{fmt.Sprintf(rejected, claudeResetsAt, ""), tool, failed}, nil},
		{"the turn finished", []string{fmt.Sprintf(rejected, claudeResetsAt, ""), done}, nil},
		{"within the limit", []string{`{"type":"rate_limit_event","rate_limit_info":{"status":"allowed_warning","resetsAt":1796648400}}`, failed}, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			usage, err := formatClaude(strings.NewReader(strings.Join(test.lines, "\n")+"\n"), io.Discard, "", nil, steppingClock())
			if err != nil {
				t.Fatal(err)
			}
			var got *runnerv1.UsageLimit
			if usage != nil {
				got = usage.UsageLimit
			}
			if !sameLimit(got, test.want) {
				t.Fatalf("limit = %+v, want %+v", got, test.want)
			}
		})
	}
}

// A runner in Berlin: Codex and Claude Code write its local time, without
// naming the zone. clockStart is 10:00 there.
func TestALimitMessageResetsAtTheTimeItNames(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip(err)
	}
	local := func(month time.Month, day, hour, minute int) time.Time {
		return time.Date(2026, month, day, hour, minute, 0, 0, berlin).UTC()
	}
	probe := clockStart.Add(limitProbe)
	for _, test := range []struct {
		text   string
		at     time.Time
		source string
	}{
		{"You’ve hit your usage limit. Try again at 3:04 PM.", local(12, 7, 15, 4), runnerv1.LimitFromMessage},
		{"You’ve hit your usage limit. Visit https://chatgpt.com/settings/usage to purchase more credits or try again at 3:04 PM.", local(12, 7, 15, 4), runnerv1.LimitFromMessage},
		// Earlier in the day than now is tomorrow.
		{"You've hit your usage limit. Try again at 9:30 AM.", local(12, 8, 9, 30), runnerv1.LimitFromMessage},
		{"You’ve hit your usage limit. Try again at Dec 14th, 2026 3:04 PM.", local(12, 14, 15, 4), runnerv1.LimitFromMessage},
		{"You’ve hit your usage limit. Try again at Jan 1st, 2027 12:05 AM.", local(1, 1, 0, 5).AddDate(1, 0, 0), runnerv1.LimitFromMessage},
		{"You’ve hit your usage limit for GPT-5.5. Switch to another model now, or try again later.", probe, runnerv1.LimitFromProbe},
		{"You’ve hit your usage limit. Try again later.", probe, runnerv1.LimitFromProbe},
		{"You've hit your session limit · resets 3:45pm", local(12, 7, 15, 45), runnerv1.LimitFromMessage},
		{"You've hit your weekly limit · resets Mon 12:00am", local(12, 14, 0, 0), runnerv1.LimitFromMessage},
		{"You've hit your Opus limit · resets 9am", local(12, 8, 9, 0), runnerv1.LimitFromMessage},
	} {
		t.Run(test.text, func(t *testing.T) {
			got := limitInText("codex", test.text, clockStart, berlin)
			want := &runnerv1.UsageLimit{Harness: "codex", ResetsAt: test.at, Source: test.source}
			if !sameLimit(got, want) {
				t.Fatalf("limit = %+v, want %+v", got, want)
			}
		})
	}
	for _, text := range []string{
		"You hit your spend cap set in your workspace. Increase your spend cap to continue.",
		"Your workspace is out of credits. Add credits to continue.",
		"stream disconnected before completion",
	} {
		if got := limitInText("codex", text, clockStart, berlin); got != nil {
			t.Errorf("%q is a limit that resets at %v", text, got.ResetsAt)
		}
	}
}

func TestCodexReportsTheUsageLimitThatFailedItsTurn(t *testing.T) {
	stream := `{"type":"thread.started","thread_id":"th1"}
{"type":"turn.started"}
{"type":"error","message":"You’ve hit your usage limit. Try again later."}
{"type":"turn.failed","error":{"message":"You’ve hit your usage limit. Try again later."}}
`
	usage, err := formatCodex(strings.NewReader(stream), io.Discard, "", nil, steppingClock())
	if err != nil {
		t.Fatal(err)
	}
	if usage == nil || usage.UsageLimit == nil || usage.UsageLimit.Harness != "codex" || usage.UsageLimit.Source != runnerv1.LimitFromProbe {
		t.Fatalf("usage = %+v", usage)
	}
	// A later turn that completed was not stopped.
	usage, err = formatCodex(strings.NewReader(stream+`{"type":"turn.completed","usage":{"input_tokens":1,"output_tokens":1}}`+"\n"), io.Discard, "", nil, steppingClock())
	if err != nil || usage.UsageLimit != nil {
		t.Fatalf("usage = %+v, err = %v", usage, err)
	}
}

// claude -p can exit 0 when its limit stops it, so the rejection decides.
func TestRunExitsWithTempfailWhenALimitStoppedTheAgent(t *testing.T) {
	code, usagePath := runFake(t, fmt.Sprintf(`{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","resetsAt":%d,"rateLimitType":"seven_day"}}`, time.Now().Add(time.Hour).Unix())+"\n"+
		`{"type":"result","subtype":"success","is_error":false,"result":"","num_turns":1}`+"\n")
	if code != runnerv1.ExitUsageLimit {
		t.Fatalf("code = %d, want %d", code, runnerv1.ExitUsageLimit)
	}
	usage := readUsage(usagePath)
	if usage.UsageLimit == nil || usage.UsageLimit.Kind != "seven_day" || len(usage.Agents) != 1 {
		t.Fatalf("usage = %+v", usage)
	}
}

func TestAgentReportsAUsageLimitThroughACP(t *testing.T) {
	result, err := acpRun(t, Agent{Name: "implement", Harness: "claude"}, "usage_limit")
	if err != nil || result.code != runnerv1.ExitUsageLimit {
		t.Fatalf("code = %d, err = %v", result.code, err)
	}
	want := &runnerv1.UsageLimit{Harness: "claude", ResetsAt: nextClock(clockStart.In(time.Local), -1, 15, 45).UTC(), Source: runnerv1.LimitFromMessage}
	if !sameLimit(result.usage.UsageLimit, want) {
		t.Fatalf("limit = %+v, want %+v", result.usage.UsageLimit, want)
	}
	if !strings.Contains(result.stdout, "You've hit your session limit") {
		t.Errorf("stdout = %q", result.stdout)
	}
}

func sameLimit(got, want *runnerv1.UsageLimit) bool {
	if got == nil || want == nil {
		return got == want
	}
	return got.Harness == want.Harness && got.Kind == want.Kind && got.ResetsAt.Equal(want.ResetsAt) && got.Source == want.Source
}
