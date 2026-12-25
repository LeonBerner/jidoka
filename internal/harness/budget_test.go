package harness

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/step/contract"
)

func meterTokens(totals *[]int64) Meter {
	return func(usage Usage) { *totals = append(*totals, usage.Tokens) }
}

func TestEachFormatterReportsARunningTotal(t *testing.T) {
	for _, tc := range []struct {
		name   string
		format Formatter
		stream string
		want   []int64
	}{
		{"codex", func(r io.Reader, w io.Writer, cwd string, m Meter) (*Usage, error) {
			return formatCodex(r, w, cwd, m, steppingClock())
		},
			`{"type":"turn.completed","usage":{"input_tokens":100,"output_tokens":10}}` + "\n" + `{"type":"turn.completed","usage":{"input_tokens":50,"output_tokens":5}}` + "\n",
			[]int64{110, 165}},
		{"pi", func(r io.Reader, w io.Writer, cwd string, m Meter) (*Usage, error) {
			return formatPi(r, w, cwd, m, steppingClock())
		},
			`{"type":"message_end","message":{"role":"assistant","usage":{"input":10,"output":5,"cost":{"total":0.1}}}}` + "\n" + `{"type":"message_end","message":{"role":"assistant","usage":{"input":20,"output":5,"cost":{"total":0.2}}}}` + "\n",
			[]int64{15, 40}},
		{"agy", func(r io.Reader, w io.Writer, cwd string, m Meter) (*Usage, error) {
			return formatAgy(r, w, cwd, m, steppingClock())
		},
			`{"event":"result","result":{"status":"SUCCESS","num_turns":1,"usage":{"input_tokens":10,"output_tokens":5,"total_tokens":15}}}` + "\n",
			[]int64{15}},
		{"claude", func(r io.Reader, w io.Writer, cwd string, m Meter) (*Usage, error) {
			return formatClaude(r, w, cwd, m, steppingClock())
		},
			`{"type":"assistant","message":{"id":"m1","usage":{"input_tokens":100,"output_tokens":1},"content":[{"type":"text","text":"a"}]}}` + "\n" +
				`{"type":"assistant","message":{"id":"m1","usage":{"input_tokens":100,"output_tokens":20},"content":[{"type":"tool_use","id":"t1","name":"Bash","input":{}}]}}` + "\n" +
				`{"type":"assistant","message":{"id":"m2","usage":{"input_tokens":30,"output_tokens":3,"cache_read_input_tokens":200},"content":[{"type":"text","text":"b"}]}}` + "\n" +
				`{"type":"result","subtype":"success","total_cost_usd":0.5,"usage":{"input_tokens":130,"output_tokens":23,"cache_read_input_tokens":200}}` + "\n",
			[]int64{101, 120, 353, 353}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var totals []int64
			if _, err := tc.format(strings.NewReader(tc.stream), io.Discard, "/work", meterTokens(&totals)); err != nil {
				t.Fatal(err)
			}
			if !equalInts(totals, tc.want) {
				t.Fatalf("totals = %v, want %v", totals, tc.want)
			}
		})
	}
}

func equalInts(a, b []int64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestTheCodexMeterSeesTheOutputOfTheLatestTurn(t *testing.T) {
	stream := `{"type":"turn.completed","usage":{"input_tokens":0,"output_tokens":200000}}` + "\n"
	var outputs []int64
	meter := func(usage Usage) { outputs = append(outputs, *usage.Output) }
	if _, err := formatCodex(strings.NewReader(stream), io.Discard, "", meter, steppingClock()); err != nil {
		t.Fatal(err)
	}
	if !equalInts(outputs, []int64{200000}) {
		t.Fatalf("outputs = %v", outputs)
	}
}

func TestAClaudeTurnCutOffKeepsWhatItsMessagesSpent(t *testing.T) {
	stream := `{"type":"assistant","message":{"id":"m1","usage":{"input_tokens":100,"output_tokens":20},"content":[]}}` + "\n"
	usage, err := formatClaude(strings.NewReader(stream), io.Discard, "", nil, steppingClock())
	if err != nil || usage == nil || usage.Tokens != 120 || !usage.CostUnknown {
		t.Fatalf("usage = %+v, err = %v", usage, err)
	}
}

func TestACPReportsTheCostOfEachUsageUpdate(t *testing.T) {
	var costs []float64
	log := &acpLog{w: io.Discard, meter: func(u Usage) { costs = append(costs, u.Cost) }, calls: newToolLog(steppingClock()), open: map[string]*acpToolCall{}, tasks: map[string]*acpTask{}}
	for _, amount := range []string{"0.1", "0.25"} {
		var update acpUpdate
		if err := json.Unmarshal([]byte(`{"sessionUpdate":"usage_update","cost":{"amount":`+amount+`,"currency":"USD"}}`), &update); err != nil {
			t.Fatal(err)
		}
		if err := log.update(update); err != nil {
			t.Fatal(err)
		}
	}
	if len(costs) != 2 || costs[0] != 0.1 || costs[1] != 0.25 {
		t.Fatalf("costs = %v", costs)
	}
}

func fakeCodex(t *testing.T, input, output int64) string {
	t.Helper()
	program := filepath.Join(t.TempDir(), "codex")
	stream := fmt.Sprintf(`{"type":"turn.completed","usage":{"input_tokens":%d,"output_tokens":%d}}`, input, output)
	script := "#!/bin/sh\ncat >/dev/null\nprintf '%s\\n' '" + stream + "'\nexec sleep 30\n"
	if err := os.WriteFile(program, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return program
}

var noACP = func(string) (string, error) { return "", errors.New("not found") }

func TestAnAgentPastItsBudgetIsStopped(t *testing.T) {
	usagePath := filepath.Join(t.TempDir(), contract.UsageFile)
	limit := int64(2000000)
	agent := Agent{Agent: contract.Agent{Name: "implement", AgentOptions: contract.AgentOptions{Harness: "codex"}, Program: fakeCodex(t, 2100000, 0)}, Budget: &runnerv1.Budget{Tokens: &limit}}
	var out bytes.Buffer
	started := time.Now()
	code, err := agent.Run(t.Context(), "system", "task", 0, &out, io.Discard, usagePath, noACP)
	if err != nil || code == 0 {
		t.Fatalf("code = %d, err = %v", code, err)
	}
	if elapsed := time.Since(started); elapsed > 20*time.Second {
		t.Fatalf("the agent ran on for %s", elapsed)
	}
	if !strings.Contains(out.String(), "Stopped: over budget (2.1M tokens of 2M tokens)") {
		t.Fatalf("output = %q", out.String())
	}
	if usage := readUsage(usagePath); usage.Tokens != 2100000 {
		t.Fatalf("usage = %+v", usage)
	}
}

func TestACodexAgentPastItsDollarBudgetOnOutputAloneIsStopped(t *testing.T) {
	usagePath := filepath.Join(t.TempDir(), contract.UsageFile)
	usd := 1.0
	agent := Agent{Agent: contract.Agent{Name: "implement", AgentOptions: contract.AgentOptions{Harness: "codex", Model: "gpt-5.2-codex"}, Program: fakeCodex(t, 0, 200000)}, Budget: &runnerv1.Budget{USD: &usd}, Prices: []runnerv1.Price{codexPrice}}
	var out bytes.Buffer
	code, err := agent.Run(t.Context(), "system", "task", 0, &out, io.Discard, usagePath, noACP)
	if err != nil || code == 0 {
		t.Fatalf("code = %d, err = %v", code, err)
	}
	if !strings.Contains(out.String(), "Stopped: over budget") {
		t.Fatalf("output = %q", out.String())
	}
	if usage := readUsage(usagePath); usage.Cost != 2 || usage.CostUnknown {
		t.Fatalf("usage = %+v", usage)
	}
}

func TestAnEarlierAgentInTheStepCountsAgainstTheBudget(t *testing.T) {
	usagePath := filepath.Join(t.TempDir(), contract.UsageFile)
	writeUsage(usagePath, Usage{Tokens: 900})
	limit := int64(1000)
	agent := Agent{Agent: contract.Agent{Name: "review", AgentOptions: contract.AgentOptions{Harness: "codex"}, Program: fakeCodex(t, 200, 0)}, Budget: &runnerv1.Budget{Tokens: &limit}}
	var out bytes.Buffer
	if code, _ := agent.Run(t.Context(), "system", "task", 0, &out, io.Discard, usagePath, noACP); code == 0 || !strings.Contains(out.String(), "1.1k tokens of 1k tokens") {
		t.Fatalf("code = %d, output = %q", code, out.String())
	}
}

func TestADollarBudgetAHarnessCannotBeHeldToRefusesTheAgent(t *testing.T) {
	usd := 5.0
	dollars := &runnerv1.Budget{USD: &usd}
	agent := Agent{Agent: contract.Agent{Name: "implement", AgentOptions: contract.AgentOptions{Harness: "codex", Model: "gpt-5.2-codex"}, Program: fakeCodex(t, 1, 0)}, Budget: dollars}
	code, err := agent.Run(t.Context(), "system", "task", 0, io.Discard, io.Discard, "", noACP)
	if code == 0 || err == nil || !strings.Contains(err.Error(), "Codex reports no cost and prices.yaml has no price for gpt-5.2-codex") {
		t.Fatalf("code = %d, err = %v", code, err)
	}
	for _, allowed := range []Agent{
		{Agent: contract.Agent{Name: "implement", AgentOptions: contract.AgentOptions{Harness: "codex", Model: "gpt-5.2-codex"}}, Budget: dollars, Prices: []runnerv1.Price{codexPrice}},
		{Agent: contract.Agent{Name: "implement", AgentOptions: contract.AgentOptions{Harness: "codex", Model: "gpt-5.2-codex"}}, Budget: &runnerv1.Budget{USD: &usd, Tokens: new(int64(10))}},
		{Agent: contract.Agent{Name: "implement", AgentOptions: contract.AgentOptions{Harness: "claude"}}, Budget: dollars},
	} {
		if refusal := allowed.unpriced(specs[allowed.Harness]); refusal != "" {
			t.Errorf("%+v: %s", allowed, refusal)
		}
	}
}
