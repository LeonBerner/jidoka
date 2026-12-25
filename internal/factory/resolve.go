package factory

import (
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/step/contract"
)

func resolvePipelines(raw map[string]rawPipeline) (map[string]Pipeline, error) {
	resolvedRaw := map[string]rawPipeline{}
	var resolve func(name string, chain []string) (rawPipeline, error)
	resolve = func(name string, chain []string) (rawPipeline, error) {
		if done, ok := resolvedRaw[name]; ok {
			return done, nil
		}
		if idx := slices.Index(chain, name); idx >= 0 {
			cycle := strings.Join(append(append([]string(nil), chain[idx:]...), name), " -> ")
			return rawPipeline{}, fmt.Errorf("%s: extends cycle: %s", chain[idx], cycle)
		}
		current := raw[name]
		if current.extends == "" {
			resolvedRaw[name] = current
			return current, nil
		}
		if _, ok := raw[current.extends]; !ok {
			return rawPipeline{}, fmt.Errorf("%s: extends unknown pipeline %q", name, current.extends)
		}
		base, err := resolve(current.extends, append(chain, name))
		if err != nil {
			return rawPipeline{}, err
		}
		merged := rawPipeline{
			name:         current.name,
			extends:      current.extends,
			description:  base.description,
			timeout:      base.timeout,
			queueTimeout: base.queueTimeout,
			runsOn:       slices.Clone(base.runsOn),
			hasRunsOn:    base.hasRunsOn,
			isolation:    base.isolation,
			inputs:       cloneInputs(base.inputs),
			onMerge:      cloneTriggerSpecs(base.onMerge),
			hasOnMerge:   base.hasOnMerge,
			retry:        current.retry.over(base.retry),
			pushGuard:    current.pushGuard.over(base.pushGuard),
			mergeGateRun: base.mergeGateRun,
			budget:       OverrideBudget(base.budget, current.budget),
			steps:        append([]rawStep(nil), base.steps...),
		}
		if current.mergeGateRun != "" {
			merged.mergeGateRun = current.mergeGateRun
		}
		if current.description != "" {
			merged.description = current.description
		}
		if current.timeout > 0 {
			merged.timeout = current.timeout
		}
		if current.queueTimeout > 0 {
			merged.queueTimeout = current.queueTimeout
		}
		if current.hasRunsOn {
			merged.runsOn = slices.Clone(current.runsOn)
			merged.hasRunsOn = true
		}
		if current.hasIsolation {
			merged.isolation = current.isolation
		}
		if current.hasOnMerge {
			merged.onMerge = cloneTriggerSpecs(current.onMerge)
			merged.hasOnMerge = true
		}
		if len(current.inputs) > 0 {
			if merged.inputs == nil {
				merged.inputs = make(map[string]Input, len(current.inputs))
			}
			for inputName, override := range current.inputs {
				if existing, ok := merged.inputs[inputName]; ok {
					if override.Description != "" {
						existing.Description = override.Description
					}
					if override.Default != nil {
						val := *override.Default
						existing.Default = &val
					}
					merged.inputs[inputName] = existing
					continue
				}
				merged.inputs[inputName] = cloneInput(override)
			}
		}
		merged.options = contract.MergeAgentOptions(base.options, current.options)
		// A new harness gets no model, effort or advisor of the previous one.
		harnessChanged := current.options.Harness != "" && current.options.Harness != base.options.Harness
		baseStepNames := make(map[string]bool, len(merged.steps))
		for i, step := range merged.steps {
			if harnessChanged && step.options.Harness == "" && step.gate == nil && step.trigger == nil {
				merged.steps[i].options = contract.AgentOptions{}
			}
			baseStepNames[step.name] = true
		}
		afterOffsets := make(map[string]int)
		findStep := func(target string) int {
			for i, step := range merged.steps {
				if step.name == target {
					return i
				}
			}
			return -1
		}
		for _, override := range current.steps {
			if idx := findStep(override.name); idx >= 0 {
				if override.before != "" || override.after != "" {
					return rawPipeline{}, fmt.Errorf("%s: step %s: before and after cannot be used when overriding an existing step", name, override.name)
				}
				existing := merged.steps[idx]
				switch {
				case override.gate != nil:
					if existing.gate != nil {
						mergedGate := *existing.gate
						if override.gate.hasMessage {
							mergedGate.message = override.gate.message
							mergedGate.hasMessage = true
						}
						if override.gate.hasTimeout {
							mergedGate.timeoutMillis = override.gate.timeoutMillis
							mergedGate.hasTimeout = true
						}
						if override.gate.hasDetails {
							mergedGate.details = override.gate.details
							mergedGate.hasDetails = true
						}
						if override.gate.hasSendBackTo {
							mergedGate.sendBackTo = override.gate.sendBackTo
							mergedGate.hasSendBackTo = true
						}
						existing.gate = &mergedGate
					} else {
						copiedGate := *override.gate
						existing.gate = &copiedGate
						existing.trigger = nil
						existing.run = ""
						existing.hasCommand = false
						existing.timeoutMillis = 0
						existing.idleTimeoutMillis = 0
						existing.options = contract.AgentOptions{}
						existing.budget = nil
					}
				case override.trigger != nil:
					if existing.trigger != nil && (existing.trigger.linked.from != "" || override.trigger.linked.from != "") {
						existing.trigger = cloneRawTrigger(override.trigger)
					} else if existing.trigger != nil {
						mergedTrigger := cloneRawTrigger(existing.trigger)
						if override.trigger.hasPipeline {
							if override.trigger.pipeline != existing.trigger.pipeline {
								mergedTrigger.vars = maps.Clone(override.trigger.vars)
								mergedTrigger.hasVars = override.trigger.hasVars
							}
							mergedTrigger.pipeline = override.trigger.pipeline
							mergedTrigger.hasPipeline = true
						}
						if override.trigger.hasVars && (!override.trigger.hasPipeline || override.trigger.pipeline == existing.trigger.pipeline) {
							if override.trigger.vars == nil {
								mergedTrigger.vars = nil
							} else {
								if mergedTrigger.vars == nil {
									mergedTrigger.vars = make(map[string]string, len(override.trigger.vars))
								}
								maps.Copy(mergedTrigger.vars, override.trigger.vars)
							}
							mergedTrigger.hasVars = true
						}
						existing.trigger = mergedTrigger
					} else {
						existing.trigger = cloneRawTrigger(override.trigger)
						existing.gate = nil
						existing.run = ""
						existing.hasCommand = false
						existing.timeoutMillis = 0
						existing.idleTimeoutMillis = 0
						existing.options = contract.AgentOptions{}
						existing.budget = nil
					}
				case override.hasCommand:
					existing.gate = nil
					existing.trigger = nil
					existing.run = override.run
					existing.hasCommand = true
					if override.timeoutMillis > 0 {
						existing.timeoutMillis = override.timeoutMillis
					}
					if override.idleTimeoutMillis > 0 {
						existing.idleTimeoutMillis = override.idleTimeoutMillis
					}
					existing.options = contract.MergeAgentOptions(existing.options, override.options)
					existing.budget = OverrideBudget(existing.budget, override.budget)
				default:
					if existing.gate != nil {
						if override.timeoutMillis > 0 {
							return rawPipeline{}, fmt.Errorf("%s: step %s: put timeout inside gate:, not at step level", name, override.name)
						}
						if override.idleTimeoutMillis > 0 {
							return rawPipeline{}, fmt.Errorf("%s: step %s: gate steps cannot set idle_timeout", name, override.name)
						}
						if override.options != (contract.AgentOptions{}) {
							return rawPipeline{}, fmt.Errorf("%s: step %s: gate steps cannot set %s", name, override.name, contract.AgentOptionNames("or"))
						}
						if override.budget != nil {
							return rawPipeline{}, fmt.Errorf("%s: step %s: only a step that runs a command takes a budget", name, override.name)
						}
					} else if existing.trigger != nil {
						if override.timeoutMillis > 0 || override.idleTimeoutMillis > 0 {
							return rawPipeline{}, fmt.Errorf("%s: step %s: trigger steps cannot set timeout or idle_timeout", name, override.name)
						}
						if override.options != (contract.AgentOptions{}) {
							return rawPipeline{}, fmt.Errorf("%s: step %s: trigger steps cannot set %s", name, override.name, contract.AgentOptionNames("or"))
						}
						if override.budget != nil {
							return rawPipeline{}, fmt.Errorf("%s: step %s: only a step that runs a command takes a budget", name, override.name)
						}
					} else {
						if override.timeoutMillis > 0 {
							existing.timeoutMillis = override.timeoutMillis
						}
						if override.idleTimeoutMillis > 0 {
							existing.idleTimeoutMillis = override.idleTimeoutMillis
						}
						existing.options = contract.MergeAgentOptions(existing.options, override.options)
						existing.budget = OverrideBudget(existing.budget, override.budget)
					}
				}
				merged.steps[idx] = existing
				continue
			}
			if !override.hasCommand && override.gate == nil && override.trigger == nil {
				return rawPipeline{}, fmt.Errorf("%s: step %s: not in base pipeline %q; give it agent, run, gate, or trigger to add a new step", name, override.name, current.extends)
			}
			inserted := override
			if inserted.gate != nil {
				copiedGate := *inserted.gate
				inserted.gate = &copiedGate
			}
			inserted.trigger = cloneRawTrigger(inserted.trigger)
			inserted.before, inserted.after = "", ""
			switch {
			case override.before != "":
				if !baseStepNames[override.before] {
					return rawPipeline{}, fmt.Errorf("%s: step %s: before references unknown step %q in base pipeline %q", name, override.name, override.before, current.extends)
				}
				insertAt := findStep(override.before)
				merged.steps = slices.Insert(merged.steps, insertAt, inserted)
			case override.after != "":
				if !baseStepNames[override.after] {
					return rawPipeline{}, fmt.Errorf("%s: step %s: after references unknown step %q in base pipeline %q", name, override.name, override.after, current.extends)
				}
				insertAt := findStep(override.after) + 1 + afterOffsets[override.after]
				merged.steps = slices.Insert(merged.steps, insertAt, inserted)
				afterOffsets[override.after]++
			default:
				merged.steps = append(merged.steps, inserted)
			}
		}
		resolvedRaw[name] = merged
		return merged, nil
	}

	names := make([]string, 0, len(raw))
	for name := range raw {
		names = append(names, name)
	}
	sort.Strings(names)
	pipelines := make(map[string]Pipeline, len(raw))
	for _, name := range names {
		done, err := resolve(name, nil)
		if err != nil {
			return nil, err
		}
		checkoutIdx := -1
		for i, step := range done.steps {
			if step.name == "checkout" {
				checkoutIdx = i
				break
			}
		}
		steps := make([]runnerv1.Step, len(done.steps))
		for i, step := range done.steps {
			if step.gate != nil {
				msg := strings.TrimSpace(step.gate.message)
				if msg == "" {
					return nil, fmt.Errorf("%s: step %s: gate message is required", name, step.name)
				}
				if strings.ContainsRune(msg, '\x00') || !utf8.ValidString(msg) {
					return nil, fmt.Errorf("%s: step %s: gate message must be valid UTF-8 without NUL bytes", name, step.name)
				}
				if len(msg) > MaxGateMessageBytes {
					return nil, fmt.Errorf("%s: step %s: gate message must be at most %d bytes", name, step.name, MaxGateMessageBytes)
				}
				if step.gate.details != "" && !runnerv1.ValidControlFileName(step.gate.details) {
					return nil, fmt.Errorf("%s: step %s: invalid gate details filename %q (must match ^[A-Za-z0-9][A-Za-z0-9_.-]*$)", name, step.name, step.gate.details)
				}
				if i == 0 {
					return nil, fmt.Errorf("%s: step %s: gate cannot be the first step", name, step.name)
				}
				if i == len(done.steps)-1 {
					return nil, fmt.Errorf("%s: step %s: gate cannot be the last step", name, step.name)
				}
				if checkoutIdx >= 0 && i <= checkoutIdx {
					return nil, fmt.Errorf("%s: step %s: gate must appear after checkout", name, step.name)
				}
				steps[i] = runnerv1.Step{
					Name: step.name,
					Gate: &runnerv1.Gate{
						Message:       msg,
						TimeoutMillis: step.gate.timeoutMillis,
						Details:       step.gate.details,
					},
				}
				continue
			}
			if step.trigger != nil && step.trigger.linked.from != "" {
				linked := step.trigger.linked
				limit := linked.max
				if !linked.hasMax {
					limit = DefaultLinkedJobsMax
				}
				steps[i] = runnerv1.Step{
					Name: step.name,
					Trigger: &runnerv1.Trigger{
						From:      linked.from,
						Pipelines: slices.Clone(linked.pipelines),
						Max:       limit,
					},
				}
				continue
			}
			if step.trigger != nil {
				targetPipeline := strings.TrimSpace(step.trigger.pipeline)
				if targetPipeline == "" {
					return nil, fmt.Errorf("%s: step %s: trigger pipeline is required", name, step.name)
				}
				var triggerVars map[string]string
				if len(step.trigger.vars) > 0 {
					triggerVars = maps.Clone(step.trigger.vars)
				}
				steps[i] = runnerv1.Step{
					Name: step.name,
					Trigger: &runnerv1.Trigger{
						Pipeline: targetPipeline,
						Vars:     triggerVars,
					},
				}
				continue
			}
			steps[i] = runnerv1.Step{
				Name:              step.name,
				Run:               step.run,
				TimeoutMillis:     step.timeoutMillis,
				IdleTimeoutMillis: step.idleTimeoutMillis,
				AgentOptions:      contract.MergeAgentOptions(done.options, step.options),
				Budget:            step.budget,
			}
		}
		sendBackTo, err := resolveSendBack(done.steps, steps)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		if err := validateMergeGateRun(steps, done.mergeGateRun); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		pipelines[name] = Pipeline{
			Name:         done.name,
			Description:  done.description,
			Extends:      done.extends,
			Timeout:      done.timeout,
			QueueTimeout: done.queueTimeout,
			AgentOptions: done.options,
			RunsOn:       slices.Clone(done.runsOn),
			Isolation:    done.isolation,
			Inputs:       cloneInputs(done.inputs),
			OnMerge:      cloneTriggerSpecs(done.onMerge),
			Retry:        done.retry,
			PushGuard:    done.pushGuard,
			MergeGateRun: done.mergeGateRun,
			SendBackTo:   sendBackTo,
			Budget:       done.budget,
			Steps:        steps,
		}
	}
	if err := validateTriggers(pipelines, names); err != nil {
		return nil, err
	}
	return pipelines, nil
}
