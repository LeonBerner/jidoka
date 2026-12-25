package contract

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

const (
	maxGateFileBytes   = 64 << 10
	MaxGateReasonRunes = 2000
)

const (
	GateApprove     = runnerv1.MergeGateApprove
	GateHumanReview = "human_review"
)

const (
	RiskLow    = runnerv1.MergeGateLowRisk
	RiskMedium = "medium"
	RiskHigh   = "high"
)

type Gate struct {
	Decision string `json:"decision"`
	Risk     string `json:"risk"`
	Reason   string `json:"reason"`
	Tripwire bool   `json:"tripwire,omitempty"`
}

var ErrNoGate = errors.New("the merge-gate step wrote no merge-gate.json")

func ReadGate(control string) (Gate, error) {
	var gate Gate
	body, err := os.ReadFile(filepath.Join(control, GateFile))
	if errors.Is(err, os.ErrNotExist) {
		return gate, ErrNoGate
	}
	if err != nil {
		return gate, err
	}
	if len(body) > maxGateFileBytes {
		return gate, errors.New("merge-gate.json exceeds size limit")
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&gate); err != nil {
		return gate, fmt.Errorf("merge-gate.json is not valid JSON: %w", err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return gate, errors.New("merge-gate.json must contain a single JSON object")
	}
	gate.Decision = strings.TrimSpace(gate.Decision)
	gate.Risk = strings.TrimSpace(gate.Risk)
	gate.Reason = strings.TrimSpace(gate.Reason)
	switch gate.Decision {
	case GateApprove, GateHumanReview:
	case "":
		return gate, errors.New("merge-gate.json has no decision")
	default:
		return gate, fmt.Errorf("merge-gate.json has an unknown decision %q", gate.Decision)
	}
	switch gate.Risk {
	case RiskLow, RiskMedium, RiskHigh:
	case "":
		return gate, errors.New("merge-gate.json has no risk level")
	default:
		return gate, fmt.Errorf("merge-gate.json has an unknown risk level %q", gate.Risk)
	}
	if gate.Reason == "" {
		return gate, errors.New("merge-gate.json has no reason")
	}
	if utf8.RuneCountInString(gate.Reason) > MaxGateReasonRunes {
		return gate, errors.New("merge-gate.json reason exceeds 2000 characters")
	}
	return gate, nil
}

func (g Gate) Allows() bool { return runnerv1.MergeGateAllows(g.Decision, g.Risk) }
