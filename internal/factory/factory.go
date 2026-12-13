// Package factory loads a team's pipelines and automations from files.
package factory

import (
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/harness"
)

const (
	maxFileBytes = 1 << 20
	// MaxInputBytes caps the UTF-8 byte length of a pipeline input default or value.
	MaxInputBytes = 1024
	// MaxGateMessageBytes caps the UTF-8 byte length of a gate's message.
	MaxGateMessageBytes = 1024
	// ReservedInputRepo is the built-in repo variable, which pipelines cannot redeclare.
	ReservedInputRepo = "repo"
)

var (
	validName      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`)
	validInputName = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
)

// ValidName reports whether name is a valid pipeline, agent, step, or automation name.
func ValidName(name string) bool { return validName.MatchString(name) }

// ValidInputName reports whether name is a valid pipeline input name.
func ValidInputName(name string) bool { return validInputName.MatchString(name) }

// ValidateInputValue checks that an input default or runtime value is valid UTF-8,
// contains no NUL bytes, and is at most MaxInputBytes bytes long.
func ValidateInputValue(name, value string) error {
	if strings.ContainsRune(value, '\x00') {
		return fmt.Errorf("var %q must not contain NUL bytes", name)
	}
	if !utf8.ValidString(value) {
		return fmt.Errorf("var %q must be valid UTF-8", name)
	}
	if len(value) > MaxInputBytes {
		return fmt.Errorf("var %q must be at most %d bytes", name, MaxInputBytes)
	}
	return nil
}

type Factory struct {
	Pipelines   map[string]Pipeline
	Automations []Automation
	// Agents are agents/*.md by name. A step with agent: <name> runs one.
	Agents map[string]harness.Agent
	// Files are agents/*.md, prompts/*.md, scripts/* and the files in each
	// skill's folder, by path. Every run carries them into its control
	// directory, where steps read them, with its project's overlay applied
	// (FilesFor).
	Files map[string]string
	// Overlays are the project overlays in projects/: by repository as
	// stored, owner/name on github.com and host/owner/name elsewhere, each
	// project's prompts and skill files, by the path in Files they overlay.
	Overlays map[string]map[string]string
	// Sources are every file the factory was parsed from, by path. They are
	// all that is needed to rebuild it with FromSources.
	Sources map[string]string
	// Updates lists shipped factory files that are out of date, edited against
	// an older shipped version, or missing from the factory directory.
	Updates []FileUpdate
}

// Pipeline finds a pipeline by name.
func (f *Factory) Pipeline(name string) (Pipeline, bool) {
	if f == nil {
		return Pipeline{}, false
	}
	pipeline, ok := f.Pipelines[name]
	if !ok {
		return Pipeline{}, false
	}
	if !pipeline.nonEmptyComputed && len(pipeline.Inputs) > 0 && hasTriggers(pipeline) {
		pipeline.inheritedNonEmpty = f.computeInheritedNonEmpty(name)
		pipeline.nonEmptyComputed = true
	}
	return pipeline, true
}

func hasTriggers(p Pipeline) bool {
	if len(p.OnMerge) > 0 {
		return true
	}
	for _, step := range p.Steps {
		if step.Trigger != nil {
			return true
		}
	}
	return false
}

// computeInheritedNonEmpty computes inheritedNonEmpty for a pipeline on a Factory
// constructed directly in Go rather than via Load. It reads f.Pipelines without
// mutating it so concurrent Pipeline calls remain race-free.
func (f *Factory) computeInheritedNonEmpty(name string) map[string]string {
	memo := make(map[string]map[string]string)
	visiting := make(map[string]bool)
	var nonEmptyFor func(pipelineName string) map[string]string
	nonEmptyFor = func(pipelineName string) map[string]string {
		if cached, ok := memo[pipelineName]; ok {
			return cached
		}
		if visiting[pipelineName] {
			return nil
		}
		pipeline, ok := f.Pipelines[pipelineName]
		if !ok {
			return nil
		}
		visiting[pipelineName] = true
		required := make(map[string]string)
		targetLabel := pipeline.Name
		if targetLabel == "" {
			targetLabel = pipelineName
		}
		for _, req := range pipeline.RequiredInputs() {
			required[req] = targetLabel
		}
		for _, edge := range pipelineTriggerEdges(pipeline) {
			targetNonEmpty := nonEmptyFor(edge.target)
			for _, req := range slices.Sorted(maps.Keys(targetNonEmpty)) {
				if _, provided := edge.vars[req]; provided {
					continue
				}
				if _, inherited := pipeline.Inputs[req]; !inherited {
					continue
				}
				if _, exists := required[req]; !exists {
					required[req] = targetNonEmpty[req]
				}
			}
		}
		visiting[pipelineName] = false
		memo[pipelineName] = required
		return required
	}

	pipeline := f.Pipelines[name]
	required := nonEmptyFor(name)
	var inherited map[string]string
	for _, req := range slices.Sorted(maps.Keys(required)) {
		if in, ok := pipeline.Inputs[req]; ok && !in.Required() {
			if inherited == nil {
				inherited = make(map[string]string)
			}
			inherited[req] = required[req]
		}
	}
	return inherited
}

// Validate checks what depends on the control plane's own configuration, and
// reports every problem it finds.
func (f *Factory) Validate(defaultPipeline string, repositories []string) error {
	var problems []error
	if def, ok := f.Pipeline(defaultPipeline); !ok {
		problems = append(problems, fmt.Errorf("default_pipeline %q is not in the factory", defaultPipeline))
	} else if required := def.RequiredInputs(); len(required) > 0 {
		problems = append(problems, fmt.Errorf("default_pipeline %q declares required inputs (%s) and cannot be used as default_pipeline", defaultPipeline, strings.Join(required, ", ")))
	} else if _, err := def.ResolveVars(nil); err != nil {
		problems = append(problems, fmt.Errorf("default_pipeline %q: %w", defaultPipeline, err))
	}
	for _, automation := range f.Automations {
		if !slices.Contains(repositories, automation.Repo) {
			problems = append(problems, fmt.Errorf("automation %s: repository %q is not listed in config.yaml (github.repositories or forges)", automation.Name, automation.Repo))
		}
		pipeline, ok := f.Pipeline(automation.Pipeline)
		if !ok {
			problems = append(problems, fmt.Errorf("automation %s: pipeline %q is not in the factory", automation.Name, automation.Pipeline))
			continue
		}
		if _, err := pipeline.ResolveVars(automation.Vars); err != nil {
			problems = append(problems, fmt.Errorf("automation %s: %w", automation.Name, err))
		}
	}
	return errors.Join(problems...)
}

// ValidateFor is Validate against a control plane's configuration. jidoka
// start, jidoka reload, the web app's factory changes and jidoka factory check
// all check a factory with it, so they agree on what loads.
func (f *Factory) ValidateFor(jidokaConfig config.Config) error {
	return f.Validate(jidokaConfig.Server.EffectiveDefaultPipeline(), jidokaConfig.Repositories())
}

// LoadFor loads a factory directory and validates it against a control
// plane's configuration, the way jidoka start and jidoka reload do.
func LoadFor(directory string, jidokaConfig config.Config) (*Factory, error) {
	loaded, err := Load(directory)
	if err != nil {
		return nil, err
	}
	if err := loaded.ValidateFor(jidokaConfig); err != nil {
		return nil, err
	}
	return loaded, nil
}

// WithoutDirectory is a factory's problem without the factory's path on this
// machine, which is not a reader's business: the path inside the factory says
// which file it is.
func WithoutDirectory(err error, directory string) string {
	return strings.ReplaceAll(err.Error(), filepath.Clean(directory)+string(filepath.Separator), "")
}
