package factory

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	"github.com/LeonBerner/tsune/internal/step/contract"
)

const maxFactoryFiles = 4 << 20

var (
	errNoPipelines = errors.New("has no pipelines")
	errFilesTooBig = fmt.Errorf("agents, prompts, scripts, skills and project overlays must add up to less than %d MiB", maxFactoryFiles>>20)
)

type sourceKind struct {
	file      string
	directory string
	pattern   string
	nested    bool
	label     string
	carried   bool
}

func (k sourceKind) named() bool { return k.label != "" }

func (k sourceKind) holds(file string) bool {
	if k.nested {
		return strings.Contains(file, "/")
	}
	match, _ := filepath.Match(k.pattern, file)
	return match
}

func (k sourceKind) problem(relative string, err error) error {
	if k.named() {
		return fmt.Errorf("%s: %w", k.label, err)
	}
	return fmt.Errorf("%s: %w", relative, err)
}

var (
	agentsKind      = sourceKind{directory: "agents", pattern: "*.md", label: "agent", carried: true}
	automationsKind = sourceKind{directory: "automations", pattern: "*.md", label: "automation"}
	pipelinesKind   = sourceKind{directory: "pipelines", pattern: "*.yaml", label: "pipeline"}
	promptsKind     = sourceKind{directory: "prompts", pattern: "*.md", carried: true}
	skillsKind      = sourceKind{directory: "skills", nested: true, carried: true}
	projectsKind    = sourceKind{directory: "projects", nested: true, carried: true}
	pricesKind      = sourceKind{file: pricesFile}
	// sourceKinds is read in this order, so agents are known before pipelines.
	sourceKinds = []sourceKind{
		agentsKind,
		pipelinesKind,
		promptsKind,
		{directory: "scripts", pattern: "*", carried: true},
		skillsKind,
		projectsKind,
		automationsKind,
		pricesKind,
	}
)

func kindOf(path string) (sourceKind, bool) {
	directory, file, _ := strings.Cut(path, "/")
	for _, kind := range sourceKinds {
		if kind.file != "" {
			if path == kind.file {
				return kind, true
			}
			continue
		}
		if kind.directory == directory && kind.holds(file) {
			return kind, true
		}
	}
	return sourceKind{}, false
}

func Load(directory string) (*Factory, error) { return LoadOver(Shipped(), Folder{Path: directory}) }

func LoadOver(builtIn fs.FS, folder Folder) (*Factory, error) {
	layers, err := ReadLayers(builtIn, folder)
	if err != nil {
		return nil, err
	}
	factory, err := parse(layers.Sources)
	if errors.Is(err, errNoPipelines) {
		return nil, fmt.Errorf("factory %s %w", folder.Path, err)
	}
	if err != nil {
		return nil, err
	}
	factory.Origins, factory.Folder = layers.Origins, layers.Folder
	updates, err := CheckAgainst(folder.Path, builtIn)
	if err != nil {
		return nil, fmt.Errorf("manifest: %w", err)
	}
	factory.Updates = updates
	return factory, nil
}

// FromSources carries no Origins, Folder and Updates, which only a directory can tell.
func FromSources(sources map[string]string) (*Factory, error) {
	factory, err := parse(sources)
	if errors.Is(err, errNoPipelines) {
		return nil, fmt.Errorf("factory %w", err)
	}
	return factory, err
}

func checkName(kind sourceKind, relative string) error {
	base := filepath.Base(relative)
	if kind.named() && !validName.MatchString(strings.TrimSuffix(base, filepath.Ext(base))) {
		return fmt.Errorf("%s: invalid file name: use letters, digits, - and _, and start with a letter or a digit", relative)
	}
	if kind == projectsKind {
		if _, _, err := overlayPath(relative); err != nil {
			return kind.problem(relative, err)
		}
		return nil
	}
	if kind.carried && !runnerv1.FilePath.MatchString(relative) {
		return fmt.Errorf("%s: invalid file name: use letters, digits, dots, - and _, and start with a letter or a digit", relative)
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

func parse(sources map[string]string) (*Factory, error) {
	if err := checkSources(sources); err != nil {
		return nil, err
	}
	factory := &Factory{
		Pipelines: map[string]Pipeline{},
		Agents:    map[string]contract.Agent{},
		Files:     map[string]string{},
		Overlays:  map[string]map[string]string{},
		Sources:   maps.Clone(sources),
	}
	agentsProblem := eachSource(sources, agentsKind, func(name, body string) error {
		agent, err := contract.ParseAgent(name, body)
		if err != nil {
			return err
		}
		factory.Agents[name] = agent
		return nil
	})
	problems := []error{agentsProblem}
	if agentsProblem == nil {
		rawPipelines := map[string]rawPipeline{}
		pipelinesProblem := eachSource(sources, pipelinesKind, func(name, body string) error {
			pipeline, err := parsePipeline(name, body, factory.Agents)
			if err != nil {
				return err
			}
			rawPipelines[name] = pipeline
			return nil
		})
		switch {
		case pipelinesProblem != nil:
			problems = append(problems, pipelinesProblem)
		case len(rawPipelines) == 0:
			return nil, errNoPipelines
		default:
			pipelines, err := resolvePipelines(rawPipelines)
			if err != nil {
				problems = append(problems, fmt.Errorf("pipeline: %w", err))
			}
			factory.Pipelines = pipelines
		}
	}
	total := 0
	for path, body := range sources {
		kind, _ := kindOf(path)
		if !kind.carried {
			continue
		}
		if total += len(body); total > maxFactoryFiles {
			return nil, errFilesTooBig
		}
		factory.carry(path, body)
	}
	for _, name := range slices.Sorted(maps.Keys(factory.Pipelines)) {
		if err := factory.checkAgents(factory.Pipelines[name]); err != nil {
			problems = append(problems, fmt.Errorf("pipeline: %s: %w", name, err))
		}
	}
	problems = append(problems, CheckSkills(sources)...)
	problems = append(problems, factory.checkOverlays())
	if body, ok := sources[pricesFile]; ok {
		prices, err := parsePrices(body)
		if err != nil {
			problems = append(problems, fmt.Errorf("%s: %w", pricesFile, err))
		}
		factory.Prices = prices
	}
	problems = append(problems, eachSource(sources, automationsKind, func(name, body string) error {
		automation, err := parseAutomation(name, body)
		if err != nil {
			return err
		}
		factory.Automations = append(factory.Automations, automation)
		return nil
	}))
	if err := errors.Join(problems...); err != nil {
		return nil, err
	}
	return factory, nil
}

func (f *Factory) carry(path, body string) {
	kind, _ := kindOf(path)
	if !kind.carried {
		return
	}
	if kind != projectsKind {
		f.Files[path] = body
		return
	}
	// checkName checked the path.
	repo, shared, _ := overlayPath(path)
	if f.Overlays[repo] == nil {
		f.Overlays[repo] = map[string]string{}
	}
	f.Overlays[repo][shared] = body
}

func checkSources(sources map[string]string) error {
	for path, body := range sources {
		if len(body) > maxFileBytes {
			return fmt.Errorf("%s must be under 1 MiB", path)
		}
		kind, found := kindOf(path)
		if !found {
			return fmt.Errorf("%s: not a factory file", path)
		}
		if err := checkName(kind, path); err != nil {
			return err
		}
	}
	return checkSharedCase(sources)
}

func checkSharedCase(sources map[string]string) error {
	var shared []string
	for path := range sources {
		if !strings.HasPrefix(path, projectsKind.directory+"/") {
			shared = append(shared, path)
		}
	}
	return checkCase(shared, func(path string) string { return path })
}

// checkCase finds paths that are one file on a disk that ignores case, where a
// run would get either of them.
func checkCase(paths []string, name func(string) string) error {
	slices.Sort(paths)
	first := map[string]string{}
	var problems []error
	for _, path := range paths {
		folded := strings.ToLower(path)
		if other, found := first[folded]; found {
			problems = append(problems, fmt.Errorf("%s and %s differ only in case: rename or remove one of them", name(other), name(path)))
			continue
		}
		first[folded] = path
	}
	return errors.Join(problems...)
}

func eachSource(sources map[string]string, kind sourceKind, visit func(name, body string) error) error {
	var paths []string
	for path := range sources {
		if strings.HasPrefix(path, kind.directory+"/") {
			paths = append(paths, path)
		}
	}
	sort.Strings(paths)
	var problems []error
	for _, path := range paths {
		base := filepath.Base(path)
		name := strings.TrimSuffix(base, filepath.Ext(base))
		if err := visit(name, sources[path]); err != nil {
			problems = append(problems, fmt.Errorf("%s: %w", path, err))
		}
	}
	return errors.Join(problems...)
}
