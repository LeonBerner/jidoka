package factory

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/harness"
	"github.com/LeonBerner/jidoka/internal/step/contract"
	"go.yaml.in/yaml/v3"
)

type rawPipeline struct {
	name         string
	extends      string
	description  string
	timeout      time.Duration
	queueTimeout time.Duration
	override     harness.Override
	runsOn       []string
	hasRunsOn    bool
	isolation    runnerv1.Isolation
	hasIsolation bool
	inputs       map[string]Input
	onMerge      []TriggerSpec
	hasOnMerge   bool
	retry        Retry
	pushGuard    PushGuard
	mergeGateRun string
	budget       *runnerv1.Budget
	steps        []rawStep
}

type rawGate struct {
	message       string
	hasMessage    bool
	timeoutMillis int64
	hasTimeout    bool
	details       string
	hasDetails    bool
	sendBackTo    string
	hasSendBackTo bool
}

type rawGateYAML struct {
	set           bool
	message       string
	hasMessage    bool
	timeout       string
	hasTimeout    bool
	details       string
	hasDetails    bool
	sendBackTo    string
	hasSendBackTo bool
}

func (g *rawGateYAML) UnmarshalYAML(value *yaml.Node) error {
	g.set = true
	switch value.Kind {
	case yaml.ScalarNode:
		if value.Tag != "!!str" {
			return fmt.Errorf("line %d: gate must be a message string or mapping", value.Line)
		}
		g.message = value.Value
		g.hasMessage = true
		return nil
	case yaml.MappingNode:
		for i := 0; i < len(value.Content); i += 2 {
			keyNode := value.Content[i]
			valNode := value.Content[i+1]
			if keyNode.Kind != yaml.ScalarNode {
				return fmt.Errorf("line %d: gate key must be a string", keyNode.Line)
			}
			switch keyNode.Value {
			case "message":
				if g.hasMessage {
					return fmt.Errorf("line %d: duplicate gate key %q", keyNode.Line, keyNode.Value)
				}
				if valNode.Kind != yaml.ScalarNode || valNode.Tag != "!!str" {
					return fmt.Errorf("line %d: gate message must be a string", valNode.Line)
				}
				g.message = valNode.Value
				g.hasMessage = true
			case "timeout":
				if g.hasTimeout {
					return fmt.Errorf("line %d: duplicate gate key %q", keyNode.Line, keyNode.Value)
				}
				if valNode.Kind != yaml.ScalarNode || (valNode.Tag != "!!str" && valNode.Tag != "!!null") {
					return fmt.Errorf("line %d: gate timeout must be a duration string", valNode.Line)
				}
				if valNode.Tag != "!!null" {
					g.timeout = valNode.Value
				}
				g.hasTimeout = true
			case "details":
				if g.hasDetails {
					return fmt.Errorf("line %d: duplicate gate key %q", keyNode.Line, keyNode.Value)
				}
				if valNode.Kind != yaml.ScalarNode || (valNode.Tag != "!!str" && valNode.Tag != "!!null") {
					return fmt.Errorf("line %d: gate details must be a filename string", valNode.Line)
				}
				if valNode.Tag != "!!null" {
					g.details = valNode.Value
				}
				g.hasDetails = true
			case "send_back_to":
				if g.hasSendBackTo {
					return fmt.Errorf("line %d: duplicate gate key %q", keyNode.Line, keyNode.Value)
				}
				if valNode.Kind != yaml.ScalarNode || (valNode.Tag != "!!str" && valNode.Tag != "!!null") {
					return fmt.Errorf("line %d: gate send_back_to must be a step name", valNode.Line)
				}
				if valNode.Tag != "!!null" {
					g.sendBackTo = strings.TrimSpace(valNode.Value)
				}
				g.hasSendBackTo = true
			default:
				return fmt.Errorf("unknown key gate.%s on line %d", keyNode.Value, keyNode.Line)
			}
		}
		return nil
	default:
		return fmt.Errorf("line %d: gate must be a message string or mapping", value.Line)
	}
}

type rawTrigger struct {
	pipeline    string
	hasPipeline bool
	vars        map[string]string
	hasVars     bool
	linked      linkedTrigger
}

type linkedTrigger struct {
	from         string
	pipelines    []string
	hasPipelines bool
	max          int
	hasMax       bool
}

func (l linkedTrigger) set() bool { return l.from != "" || l.hasPipelines || l.hasMax }

func cloneRawTrigger(trigger *rawTrigger) *rawTrigger {
	if trigger == nil {
		return nil
	}
	copied := *trigger
	if len(trigger.vars) > 0 {
		copied.vars = maps.Clone(trigger.vars)
	}
	copied.linked.pipelines = slices.Clone(trigger.linked.pipelines)
	return &copied
}

type rawTriggerYAML struct {
	set         bool
	pipeline    string
	hasPipeline bool
	vars        map[string]string
	hasVars     bool
	linked      linkedTrigger
}

func unmarshalLinked(value *yaml.Node) (linkedTrigger, *yaml.Node, error) {
	var linked linkedTrigger
	rest := *value
	rest.Content = nil
	seen := map[string]bool{}
	for i := 0; i+1 < len(value.Content); i += 2 {
		keyNode, valNode := value.Content[i], value.Content[i+1]
		switch keyNode.Value {
		case "from", "pipelines", "max":
			if keyNode.Kind != yaml.ScalarNode {
				break
			}
			if seen[keyNode.Value] {
				return linked, nil, fmt.Errorf("line %d: duplicate trigger key %q", keyNode.Line, keyNode.Value)
			}
			seen[keyNode.Value] = true
			switch keyNode.Value {
			case "from":
				if valNode.Kind != yaml.ScalarNode || valNode.Tag != "!!str" {
					return linked, nil, fmt.Errorf("line %d: trigger from must be a file name", valNode.Line)
				}
				linked.from = strings.TrimSpace(valNode.Value)
				if !runnerv1.ValidControlFileName(linked.from) {
					return linked, nil, fmt.Errorf("line %d: trigger from %q must be a file name in $JIDOKA_DIR, such as %s", valNode.Line, valNode.Value, contract.LinkedJobsFile)
				}
			case "pipelines":
				if valNode.Kind != yaml.SequenceNode {
					return linked, nil, fmt.Errorf("line %d: trigger pipelines must be a list of pipeline names", valNode.Line)
				}
				for _, item := range valNode.Content {
					name := strings.TrimSpace(item.Value)
					if item.Kind != yaml.ScalarNode || item.Tag != "!!str" || name == "" {
						return linked, nil, fmt.Errorf("line %d: trigger pipelines must be a list of pipeline names", item.Line)
					}
					if slices.Contains(linked.pipelines, name) {
						return linked, nil, fmt.Errorf("line %d: trigger pipelines names %q twice", item.Line, name)
					}
					linked.pipelines = append(linked.pipelines, name)
				}
				linked.hasPipelines = true
			case "max":
				count, err := strconv.Atoi(valNode.Value)
				if valNode.Kind != yaml.ScalarNode || valNode.Tag != "!!int" || err != nil || count < 1 {
					return linked, nil, fmt.Errorf("line %d: trigger max must be a whole number of at least 1", valNode.Line)
				}
				linked.max, linked.hasMax = count, true
			}
			continue
		}
		rest.Content = append(rest.Content, keyNode, valNode)
	}
	return linked, &rest, nil
}

func unmarshalTriggerMapping(value *yaml.Node, fieldName string) (pipeline string, hasPipeline bool, vars map[string]string, hasVars bool, err error) {
	var hasPipelineKey bool
	for i := 0; i < len(value.Content); i += 2 {
		keyNode := value.Content[i]
		valNode := value.Content[i+1]
		if keyNode.Kind != yaml.ScalarNode {
			return "", false, nil, false, fmt.Errorf("line %d: %s key must be a string", keyNode.Line, fieldName)
		}
		switch keyNode.Value {
		case "pipeline":
			if hasPipelineKey {
				return "", false, nil, false, fmt.Errorf("line %d: duplicate %s key %q", keyNode.Line, fieldName, keyNode.Value)
			}
			if valNode.Kind != yaml.ScalarNode || valNode.Tag != "!!str" {
				return "", false, nil, false, fmt.Errorf("line %d: %s pipeline must be a string", valNode.Line, fieldName)
			}
			pipeline = valNode.Value
			hasPipelineKey = true
			hasPipeline = true
		case "vars":
			if hasVars {
				return "", false, nil, false, fmt.Errorf("line %d: duplicate %s key %q", keyNode.Line, fieldName, keyNode.Value)
			}
			if valNode.Kind == yaml.ScalarNode && valNode.Tag == "!!null" {
				hasVars = true
				vars = nil
				continue
			}
			if valNode.Kind != yaml.MappingNode {
				return "", false, nil, false, fmt.Errorf("line %d: %s vars must be a mapping of string values", valNode.Line, fieldName)
			}
			parsed := make(map[string]string, len(valNode.Content)/2)
			for j := 0; j < len(valNode.Content); j += 2 {
				varKey := valNode.Content[j]
				varVal := valNode.Content[j+1]
				if varKey.Kind != yaml.ScalarNode || varKey.Tag != "!!str" {
					return "", false, nil, false, fmt.Errorf("line %d: %s var name must be a string", varKey.Line, fieldName)
				}
				if _, dup := parsed[varKey.Value]; dup {
					return "", false, nil, false, fmt.Errorf("line %d: duplicate %s var %q", varKey.Line, fieldName, varKey.Value)
				}
				if varVal.Kind != yaml.ScalarNode || varVal.Tag != "!!str" {
					return "", false, nil, false, fmt.Errorf("line %d: %s var %q must be a string", varVal.Line, fieldName, varKey.Value)
				}
				parsed[varKey.Value] = varVal.Value
			}
			vars = parsed
			hasVars = true
		default:
			return "", false, nil, false, fmt.Errorf("unknown key %s.%s on line %d", fieldName, keyNode.Value, keyNode.Line)
		}
	}
	return pipeline, hasPipeline, vars, hasVars, nil
}

func (t *rawTriggerYAML) UnmarshalYAML(value *yaml.Node) error {
	t.set = true
	switch value.Kind {
	case yaml.ScalarNode:
		if value.Tag != "!!str" {
			return fmt.Errorf("line %d: trigger must be a pipeline name or mapping", value.Line)
		}
		t.pipeline = value.Value
		t.hasPipeline = true
		return nil
	case yaml.MappingNode:
		linked, rest, err := unmarshalLinked(value)
		if err != nil {
			return err
		}
		pipeline, hasPipeline, vars, hasVars, err := unmarshalTriggerMapping(rest, "trigger")
		if err != nil {
			return err
		}
		t.linked = linked
		t.pipeline = pipeline
		t.hasPipeline = hasPipeline
		t.vars = vars
		t.hasVars = hasVars
		return nil
	default:
		return fmt.Errorf("line %d: trigger must be a pipeline name or mapping", value.Line)
	}
}

func unmarshalSample(value *yaml.Node) (*float64, *yaml.Node, error) {
	var sample *float64
	rest := *value
	rest.Content = nil
	for i := 0; i+1 < len(value.Content); i += 2 {
		keyNode, valNode := value.Content[i], value.Content[i+1]
		if keyNode.Kind != yaml.ScalarNode || keyNode.Value != "sample" {
			rest.Content = append(rest.Content, keyNode, valNode)
			continue
		}
		if sample != nil {
			return nil, nil, fmt.Errorf("line %d: duplicate on_merge key %q", keyNode.Line, keyNode.Value)
		}
		var rate float64
		number := valNode.Kind == yaml.ScalarNode && (valNode.Tag == "!!float" || valNode.Tag == "!!int")
		// The comparison is false for .nan too.
		if !number || valNode.Decode(&rate) != nil || !(rate >= 0 && rate <= 1) {
			return nil, nil, fmt.Errorf("line %d: on_merge sample must be a number from 0 to 1, such as 0.2", valNode.Line)
		}
		sample = &rate
	}
	return sample, &rest, nil
}

func parseOnMerge(value *yaml.Node) ([]TriggerSpec, bool, error) {
	if value == nil || value.Kind == 0 {
		return nil, false, nil
	}
	decodeItem := func(node *yaml.Node) (TriggerSpec, error) {
		if node.Kind != yaml.MappingNode {
			return TriggerSpec{}, fmt.Errorf("line %d: on_merge entry must be a mapping", node.Line)
		}
		sample, rest, err := unmarshalSample(node)
		if err != nil {
			return TriggerSpec{}, err
		}
		pipeline, _, vars, _, err := unmarshalTriggerMapping(rest, "on_merge")
		if err != nil {
			return TriggerSpec{}, err
		}
		pipeline = strings.TrimSpace(pipeline)
		if pipeline == "" {
			return TriggerSpec{}, fmt.Errorf("line %d: on_merge pipeline is required", node.Line)
		}
		var copiedVars map[string]string
		if len(vars) > 0 {
			copiedVars = maps.Clone(vars)
		}
		return TriggerSpec{Pipeline: pipeline, Vars: copiedVars, Sample: sample}, nil
	}
	switch value.Kind {
	case yaml.ScalarNode:
		if value.Tag == "!!null" {
			return nil, true, nil
		}
		return nil, false, fmt.Errorf("line %d: on_merge must be a mapping or list of mappings", value.Line)
	case yaml.MappingNode:
		spec, err := decodeItem(value)
		if err != nil {
			return nil, false, err
		}
		return []TriggerSpec{spec}, true, nil
	case yaml.SequenceNode:
		if len(value.Content) == 0 {
			return nil, true, nil
		}
		specs := make([]TriggerSpec, 0, len(value.Content))
		for _, item := range value.Content {
			spec, err := decodeItem(item)
			if err != nil {
				return nil, false, err
			}
			specs = append(specs, spec)
		}
		return specs, true, nil
	default:
		return nil, false, fmt.Errorf("line %d: on_merge must be a mapping or list of mappings", value.Line)
	}
}

type rawStep struct {
	name              string
	before            string
	after             string
	run               string
	hasCommand        bool
	gate              *rawGate
	trigger           *rawTrigger
	timeoutMillis     int64
	idleTimeoutMillis int64
	override          harness.Override
	budget            *runnerv1.Budget
}

type overrideYAML struct {
	Harness string `yaml:"harness"`
	Model   string `yaml:"model"`
	Effort  string `yaml:"effort"`
	Advisor string `yaml:"advisor"`
}

func parseOverride(raw overrideYAML) (harness.Override, error) {
	override := harness.TrimOverride(harness.Override(raw))
	return override, harness.ValidateOverride(override)
}
