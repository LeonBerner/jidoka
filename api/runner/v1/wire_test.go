package runnerv1

import (
	"bytes"
	"encoding/json"
	"flag"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

var update = flag.Bool("update", false, "rewrite testdata/*.json from the payloads")

var checkpoint = &Checkpoint{
	FailedStep:   "review",
	HeadSHA:      "1111111111111111111111111111111111111111",
	BaseRef:      "origin/main",
	BaseSHA:      "2222222222222222222222222222222222222222",
	Patch:        []byte("diff --git a/x b/x\n"),
	Worktree:     []byte("diff --git a/y b/y\n"),
	ControlFiles: map[string]string{"review.json": `{"verdict":"approve"}`},
}

var event = RunEvent{
	Sequence: 7,
	Time:     "2026-12-05T12:00:00Z",
	Type:     "output",
	Stream:   "stdout",
	Message:  "building",
	Encoding: "base64",
	Data:     "aGVsbG8=",
}

var hello = Hello{
	Harnesses:      []string{StepsHarness, "claude"},
	Labels:         []string{"macos"},
	Isolation:      IsolationProcess,
	Probed:         true,
	Kind:           "local (seatbelt)",
	Slots:          2,
	WarmWorkspaces: true,
}

var runRequest = RunRequest{
	StartedBy:    &StartedBy{Login: "ana", Email: "5+ana@users.noreply.github.com", From: "from the web app"},
	RunID:        "run_0123456789abcdef01234567",
	JobID:        "j_0123456789abcdef",
	ParentJobID:  "j_fedcba9876543210",
	MergeSHA:     "3333333333333333333333333333333333333333",
	Pipeline:     "default",
	Repository:   "github.com/owner/repo",
	Branch:       "jidoka/j_0123456789abcdef",
	BaseBranch:   "main",
	BaseSHA:      "5555555555555555555555555555555555555555",
	HeadSHA:      "6666666666666666666666666666666666666666",
	ReplayPR:     7,
	FailedCheck:  "ci / test",
	Issue:        "#12",
	PartOf:       "owner/home#3",
	ParentJobURL: "https://jidoka.example.com/#/jobs/j_fedcba9876543210",
	Vars:         map[string]string{"repo": "owner/repo"},
	Inputs:       map[string]string{"issue": "42"},
	Prompt:       "Fix the bug.",
	Files:        map[string]string{"prompts/plan.md": "Plan it."},
	Steps: []Step{{
		Name:              "plan",
		Run:               "claude -p",
		Gate:              &Gate{Message: "Ship it?", TimeoutMillis: 60_000, Details: "plan.md"},
		Trigger:           &Trigger{Pipeline: "docs", Vars: map[string]string{"topic": "api"}, From: "jobs.json", Pipelines: []string{"default"}, Max: 10},
		Budget:            &Budget{Tokens: new(int64(500_000)), USD: new(2.5)},
		TimeoutMillis:     600_000,
		IdleTimeoutMillis: 60_000,
		Harness:           "claude",
		Model:             "opus",
		Effort:            "high",
		Advisor:           "fable",
		TraceParent:       "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01",
	}},
	TimeoutMillis: 3_600_000,
	GitName:       "jidoka[bot]",
	GitEmail:      "bot@example.test",
	ForgeKind:     "github",
	ForgeAPIURL:   "https://api.github.com",
	ForgeToken:    "ghs_token",
	AgentToken:    "ghs_agent_token",
	Read: []ReadRepository{{
		Repository:  "git.example.test/acme/home",
		Commit:      "89abcdef0123456789abcdef0123456789abcdef",
		Home:        true,
		ForgeKind:   "forgejo",
		ForgeAPIURL: "https://git.example.test/api/v1",
		Token:       "read_token",
	}},
	Unreadable: []string{"acme/secret"},
	Siblings: []Sibling{{
		JobID:            "j_00112233445566aa",
		Repository:       "acme/payments",
		Title:            "Add currency to GET /prices",
		State:            "waiting",
		PullRequest:      9,
		PullRequestState: "open",
		Branch:           "jidoka/j_00112233445566aa",
	}},
	ResumeFromStep: "review",
	Checkpoint:     checkpoint,
	PushGuard: &PushGuard{
		Protect:  []string{"**/package.json"},
		Allow:    []string{"docs/package.json"},
		MaxFiles: 100,
		MaxBytes: 1 << 20,
		Scanner:  "gitleaks stdin --redact",
	},
	PushAllowedBy: "ana",
	Warm: &Warm{
		Key:    "3f2a91c0d4e5f60718293a4b5c6d7e8f90a1b2c3d4e5f60718293a4b5c6d7e8f",
		Commit: "1a2b3c4d5e6f708192a3b4c5d6e7f8091a2b3c4d",
		Run:    "npm ci\n",
	},
	Prices: []Price{{Model: "gpt-5.2-codex", Input: 1.25, CachedInput: new(0.125), Output: 10}},
	Budget: &Budget{Tokens: new(int64(2_000_000)), USD: new(10.0)},
}

var completion = Completion{
	RunID:  "run_0123456789abcdef01234567",
	State:  "waiting",
	Report: &Report{Outcome: OutcomeFailed, Summary: "Review failed.", FailedStep: "review"},
	Tokens: new(int64(1200)),
	Cost:   new(0.42),
	Error:  "step review exited 1",
	Stages: []StageResult{{
		Name:           "review",
		Kind:           "agent",
		State:          "failed",
		Outcome:        OutcomeFailed,
		Tokens:         new(int64(1200)),
		Cost:           new(0.42),
		CostUnknown:    true,
		StartedAt:      time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC),
		DurationMillis: 9000,
		Error:          "exit 1",
		Agents: []Agent{{
			Name:              "reviewer",
			Harness:           "claude",
			Model:             "opus",
			Effort:            "high",
			Advisor:           "fable",
			StartedAt:         time.Date(2026, 12, 5, 12, 0, 1, 0, time.UTC),
			EndedAt:           time.Date(2026, 12, 5, 12, 0, 9, 0, time.UTC),
			InputTokens:       new(int64(1000)),
			OutputTokens:      new(int64(200)),
			CachedInputTokens: new(int64(600)),
			ContextTokens:     3000,
			Tools: []ToolCall{{
				Name:      "Bash",
				StartedAt: time.Date(2026, 12, 5, 12, 0, 2, 0, time.UTC),
				EndedAt:   time.Date(2026, 12, 5, 12, 0, 3, 0, time.UTC),
				Failed:    true,
			}},
			ToolsDropped: 3,
			Repeats:      []ToolRepeat{{Name: "Bash", Count: 3, Failed: true}},
		}},
	}},
	Patch: []byte("diff --git a/z b/z\n"),
	Ship: &Ship{
		Verdict:           "approve",
		WithoutReview:     true,
		Hold:              "review.json is invalid",
		Head:              "4444444444444444444444444444444444444444",
		MergeGateDecision: "merge",
		MergeGateRisk:     "low",
		MergeGateReason:   "Docs only.",
	},
	FailedStep:   "review",
	GateStep:     "approve",
	GateDetails:  "Looks fine.",
	Checkpoint:   checkpoint,
	Warm:         WarmBuilt,
	Triggers:     []TriggerRequest{{Step: "docs", Pipeline: "docs", Vars: map[string]string{"topic": "api"}, Jobs: []LinkedJob{{Repo: "acme/storefront", Title: "Show the currency", Prompt: "Show the currency next to each price.", Pipeline: "default", Vars: map[string]string{"topic": "api"}, OnPR: []LinkedJob{{Repo: "acme/mobile", Prompt: "Read the currency."}}, OnMerge: []LinkedJob{{Repo: "acme/docs", Prompt: "Document the currency."}}}}}},
	Change:       &Change{BaseSHA: "5555555555555555555555555555555555555555", Files: 3, Additions: 40, Deletions: 7},
	LessonGroups: `[{"statement":"Wrap errors with context.","change":"rule","evidence":["ev_1"]}]`,
	Route: &Route{
		Playbook:      "bug-fix",
		PlaybookTitle: "Bug fix",
		Reason:        "The handler returned 500 for an unknown ID.",
		Principles:    []RoutePrinciple{{Name: "fix-root-causes", Title: "Fix root causes"}},
		Checks:        []string{"go test ./internal/webhooks/..."},
		Invalid:       "route.json has no reason",
	},
	CheckCause: &CheckCause{Cause: CauseFlaky, Evidence: "TestDial timed out on main too.", Paths: []string{"net/dial_test.go"}},
	Reviews: []Review{{
		Step:    "review",
		Head:    "6666666666666666666666666666666666666666",
		Verdict: ReviewRevisionNeeded,
		Summary: "The lease is renewed too late.",
		Findings: []ReviewFinding{{
			File:        "internal/runner/lease.go",
			Line:        42,
			Unambiguous: true,
			Text:        "Renew the lease before it expires.",
			Addressed:   true,
			Reason:      "The caller already renews it.",
		}},
		FindingsDropped: 2,
	}},
	Holdout: &Holdout{
		PullRequest: 7,
		Files:       []string{"internal/calc/calc_test.go"},
		Command:     []string{"go", "test", "./..."},
		ExitCode:    1,
		Passed:      true,
		Output:      "--- FAIL: TestAdd",
	},
	PushHeld:   &PushHeld{Findings: []string{"changes protected path .github/workflows/ci.yml"}},
	UsageLimit: &UsageLimit{Harness: "claude", Kind: "five_hour", ResetsAt: time.Date(2026, 12, 19, 15, 45, 0, 0, time.UTC), Source: LimitFromEvent},
	OverBudget: &OverBudget{Scope: ScopeStep, Unit: UnitTokens, Limit: 500_000, Spent: 600_000, Step: "review"},
}

var runnerMessage = RunnerMessage{
	Hello:      &hello,
	Ready:      &Ready{},
	Heartbeat:  &Heartbeat{RunID: "run_0123456789abcdef01234567"},
	Events:     &Events{RunID: "run_0123456789abcdef01234567", Events: []json.RawMessage{mustMarshal(event)}},
	Completion: &completion,
}

var controlMessage = ControlMessage{
	Welcome: &Welcome{},
	Run:     &runRequest,
	Cancel:  &Cancel{RunID: "run_0123456789abcdef01234567"},
	Ack:     &Ack{RunID: "run_0123456789abcdef01234567", Of: AckEvents, Cursor: 7, Error: "run is not active", Retry: true},
}

// payloads is every message on the wire, by the testdata file that pins its
// JSON. Each sets every field, so a field nobody pinned fails the test. A
// RunnerMessage or ControlMessage on the wire sets one field; the samples set
// them all to pin every name.
var payloads = map[string]any{
	"hello":          hello,
	"runner_message": runnerMessage,

	"control_message": controlMessage,

	"exchange_request": ExchangeRequest{
		Hello:      hello,
		Messages:   []RunnerMessage{runnerMessage},
		WaitMillis: 25_000,
	},
	"exchange_response":     ExchangeResponse{Messages: []ControlMessage{controlMessage}},
	"refresh_token_request": RefreshTokenRequest{RunID: "run_0123456789abcdef01234567"},
	"run_request":           runRequest,
	"run_event":             event,
	"run_event_page":        RunEventPage{Cursor: 7, Events: []json.RawMessage{mustMarshal(event)}},
	"refreshed_token":       RefreshedToken{Token: "ghs_fresh", Agent: "ghs_fresh_agent", Read: map[string]string{"acme/home": "ghs_fresh_read"}},
	"completion":            completion,
}

func mustMarshal(value any) json.RawMessage {
	body, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return body
}

func TestEveryPayloadMatchesItsGoldenJSON(t *testing.T) {
	for name, payload := range payloads {
		t.Run(name, func(t *testing.T) {
			if zero := zeroFields(reflect.ValueOf(payload), reflect.TypeOf(payload).Name()); len(zero) > 0 {
				t.Fatalf("set every field of the sample so the golden file pins it: %s", strings.Join(zero, ", "))
			}
			got, err := json.MarshalIndent(payload, "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, '\n')
			path := filepath.Join("testdata", name+".json")
			if *update {
				if err := os.WriteFile(path, got, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("%v (run go test -update to write it)", err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("the wire shape of %s changed; if that is intended, run go test -update.\ngot:\n%s\nwant:\n%s", name, got, want)
			}
			back := reflect.New(reflect.TypeOf(payload))
			if err := json.Unmarshal(want, back.Interface()); err != nil {
				t.Fatal(err)
			}
			var compact bytes.Buffer
			if err := json.Compact(&compact, mustMarshal(back.Interface())); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(compact.Bytes(), mustMarshal(payload)) {
				t.Fatalf("%s does not survive a round trip:\n%s", name, compact.Bytes())
			}
		})
	}
}

// zeroFields names each field below value that holds its zero value, so a
// sample payload cannot leave a field out of its golden file.
func zeroFields(value reflect.Value, path string, within ...reflect.Type) []string {
	switch value.Kind() {
	case reflect.Pointer:
		if value.IsNil() {
			return []string{path}
		}
		return zeroFields(value.Elem(), path, within...)
	case reflect.Struct:
		if slices.Contains(within, value.Type()) {
			// A type that holds itself, as a linked job holds the ones after
			// it, is pinned where it first appears.
			return nil
		}
		within = append(within, value.Type())
		var zero []string
		for i := range value.NumField() {
			field := value.Type().Field(i)
			if field.IsExported() {
				zero = append(zero, zeroFields(value.Field(i), path+"."+field.Name, within...)...)
			}
		}
		return zero
	case reflect.Slice, reflect.Map:
		if value.Len() == 0 {
			return []string{path}
		}
		if value.Kind() == reflect.Slice {
			return zeroFields(value.Index(0), path+"[0]", within...)
		}
		return nil
	}
	if value.IsZero() {
		return []string{path}
	}
	return nil
}

func TestEveryWireTypeIsPinned(t *testing.T) {
	pinned := map[string]bool{}
	for _, payload := range payloads {
		collectTypes(reflect.TypeOf(payload), pinned)
	}
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fileSet := token.NewFileSet()
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(fileSet, file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(parsed, func(node ast.Node) bool {
			spec, ok := node.(*ast.TypeSpec)
			if !ok {
				return true
			}
			fields, ok := spec.Type.(*ast.StructType)
			if !ok || !spec.Name.IsExported() {
				return false
			}
			for _, field := range fields.Fields.List {
				if field.Tag != nil && strings.Contains(field.Tag.Value, `json:"`) && !pinned[spec.Name.Name] {
					t.Errorf("%s goes on the wire but no payload in wire_test.go pins it", spec.Name.Name)
					break
				}
			}
			return false
		})
	}
}

func collectTypes(typ reflect.Type, seen map[string]bool) {
	switch typ.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Map:
		collectTypes(typ.Elem(), seen)
	case reflect.Struct:
		if seen[typ.Name()] {
			return
		}
		seen[typ.Name()] = true
		for i := range typ.NumField() {
			collectTypes(typ.Field(i).Type, seen)
		}
	}
}
