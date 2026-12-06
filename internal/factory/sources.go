package factory

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"sort"
	"strings"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/harness"
)

// Every run carries the factory's files, so they share one size limit.
const maxFactoryFiles = 4 << 20

var (
	errNoPipelines = errors.New("has no pipelines")
	errFilesTooBig = fmt.Errorf("agents, prompts and scripts must add up to less than %d MiB", maxFactoryFiles>>20)
)

// A sourceKind is a directory of factory files. Named kinds hold one
// definition per file and report problems under their label. The rest are
// files that steps read, reported by path.
type sourceKind struct {
	directory string
	pattern   string
	label     string
}

func (k sourceKind) named() bool { return k.label != "" }

// carried reports whether runs carry these files into their control directory.
func (k sourceKind) carried() bool {
	return k.directory == "agents" || k.directory == "prompts" || k.directory == "scripts"
}

// problem words an error under the kind's label, or under the file's path.
func (k sourceKind) problem(relative string, err error) error {
	if k.named() {
		return fmt.Errorf("%s: %w", k.label, err)
	}
	return fmt.Errorf("%s: %w", relative, err)
}

var (
	agentsKind      = sourceKind{"agents", "*.md", "agent"}
	automationsKind = sourceKind{"automations", "*.md", "automation"}
	// pipelineKinds are read in this order, and a name may appear in only one.
	pipelineKinds = []sourceKind{
		{"pipelines", "*.yaml", "pipeline"},
		{"presets", "*.yaml", "pipeline"},
	}
	// sourceKinds is read in this order, so agents are known before pipelines.
	sourceKinds = []sourceKind{
		agentsKind,
		pipelineKinds[0],
		pipelineKinds[1],
		{"prompts", "*.md", ""},
		{"scripts", "*", ""},
		automationsKind,
	}
)

// Load reads and validates a factory directory.
func Load(directory string) (*Factory, error) {
	for _, subdir := range []string{"pipelines", "presets"} {
		if old, _ := filepath.Glob(filepath.Join(directory, subdir, "*.toml")); len(old) > 0 {
			return nil, fmt.Errorf("pipeline: %s is TOML, and Jidoka now reads YAML. Rewrite it as %s", old[0], strings.TrimSuffix(old[0], ".toml")+".yaml")
		}
	}
	sources, err := readSources(directory)
	if err != nil {
		return nil, err
	}
	factory, err := parse(sources)
	if errors.Is(err, errNoPipelines) {
		return nil, fmt.Errorf("factory %s %w", directory, err)
	}
	if err != nil {
		return nil, err
	}
	updates, err := Check(directory)
	if err != nil {
		return nil, fmt.Errorf("manifest: %w", err)
	}
	factory.Updates = updates
	return factory, nil
}

// FromSources rebuilds a factory from the Sources of one that was loaded, with
// the same validation as Load. It carries no Updates, which only a directory
// can tell.
func FromSources(sources map[string]string) (*Factory, error) {
	factory, err := parse(sources)
	if errors.Is(err, errNoPipelines) {
		return nil, fmt.Errorf("factory %w", err)
	}
	return factory, err
}

// readSources reads a factory directory's files by path, refusing anything
// that is not a regular file under the size limit.
func readSources(directory string) (map[string]string, error) {
	sources := map[string]string{}
	total := 0
	for _, kind := range sourceKinds {
		paths, err := filepath.Glob(filepath.Join(directory, kind.directory, kind.pattern))
		if err != nil {
			return nil, kind.problem(kind.directory, err)
		}
		sort.Strings(paths)
		for _, path := range paths {
			relative := kind.directory + "/" + filepath.Base(path)
			if err := checkName(kind, relative); err != nil {
				return nil, err
			}
			body, err := readFile(path)
			if err != nil {
				return nil, kind.problem(relative, err)
			}
			if kind.carried() {
				if total += len(body); total > maxFactoryFiles {
					return nil, errFilesTooBig
				}
			}
			sources[relative] = body
		}
	}
	return sources, nil
}

// checkName holds a file to the name rules of its kind.
func checkName(kind sourceKind, relative string) error {
	base := filepath.Base(relative)
	if kind.named() && !validName.MatchString(strings.TrimSuffix(base, filepath.Ext(base))) {
		return kind.problem(relative, fmt.Errorf("invalid file name %q", base))
	}
	if kind.carried() && !runnerv1.FilePath.MatchString(relative) {
		return kind.problem(relative, errors.New("invalid file name"))
	}
	return nil
}

func readFile(path string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Size() > maxFileBytes {
		return "", fmt.Errorf("%s must be a regular file under 1 MiB", path)
	}
	body, err := os.ReadFile(path)
	return string(body), err
}

// parse validates a factory's files and builds it. It touches no disk.
func parse(sources map[string]string) (*Factory, error) {
	if err := checkSources(sources); err != nil {
		return nil, err
	}
	factory := &Factory{
		Pipelines: map[string]Pipeline{},
		Agents:    map[string]harness.Agent{},
		Files:     map[string]string{},
		Sources:   maps.Clone(sources),
	}
	if err := eachSource(sources, agentsKind, func(name, body string) error {
		agent, err := harness.ParseAgent(name, body)
		if err != nil {
			return err
		}
		factory.Agents[name] = agent
		return nil
	}); err != nil {
		return nil, err
	}
	rawPipelines := map[string]rawPipeline{}
	pipelineSources := map[string]string{}
	for _, kind := range pipelineKinds {
		if err := eachSource(sources, kind, func(name, body string) error {
			relPath := kind.directory + "/" + name + ".yaml"
			if prev, exists := pipelineSources[name]; exists {
				return fmt.Errorf("duplicate pipeline %q defined in both %s and %s", name, prev, relPath)
			}
			pipeline, err := parsePipeline(name, body, factory.Agents)
			if err != nil {
				return err
			}
			rawPipelines[name] = pipeline
			pipelineSources[name] = relPath
			return nil
		}); err != nil {
			return nil, err
		}
	}
	if len(rawPipelines) == 0 {
		return nil, errNoPipelines
	}
	pipelines, err := resolvePipelines(rawPipelines)
	if err != nil {
		return nil, fmt.Errorf("pipeline: %w", err)
	}
	factory.Pipelines = pipelines
	total := 0
	for path, body := range sources {
		if directory, _, _ := strings.Cut(path, "/"); directory == "agents" || directory == "prompts" || directory == "scripts" {
			if total += len(body); total > maxFactoryFiles {
				return nil, errFilesTooBig
			}
			factory.Files[path] = body
		}
	}
	if err := eachSource(sources, automationsKind, func(name, body string) error {
		automation, err := parseAutomation(name, body)
		if err != nil {
			return err
		}
		factory.Automations = append(factory.Automations, automation)
		return nil
	}); err != nil {
		return nil, err
	}
	return factory, nil
}

// checkSources refuses a path no directory of a factory holds, and a file over
// the size limit readFile enforces. Load never produces either, so only a
// stored snapshot can.
func checkSources(sources map[string]string) error {
	for path, body := range sources {
		if len(body) > maxFileBytes {
			return fmt.Errorf("%s must be under 1 MiB", path)
		}
		directory, file, _ := strings.Cut(path, "/")
		found := false
		for _, kind := range sourceKinds {
			if kind.directory != directory {
				continue
			}
			if match, _ := filepath.Match(kind.pattern, file); !match {
				continue
			}
			if err := checkName(kind, path); err != nil {
				return err
			}
			found = true
		}
		if !found {
			return fmt.Errorf("%s: not a factory file", path)
		}
	}
	return nil
}

// eachSource visits one kind's files in name order, the way a directory read
// would, and words a problem under the kind's label.
func eachSource(sources map[string]string, kind sourceKind, visit func(name, body string) error) error {
	var paths []string
	for path := range sources {
		if strings.HasPrefix(path, kind.directory+"/") {
			paths = append(paths, path)
		}
	}
	sort.Strings(paths)
	for _, path := range paths {
		base := filepath.Base(path)
		name := strings.TrimSuffix(base, filepath.Ext(base))
		if err := visit(name, sources[path]); err != nil {
			return kind.problem(path, fmt.Errorf("%s: %w", name, err))
		}
	}
	return nil
}
