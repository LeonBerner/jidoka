package factory

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/harness"
)

// Every run carries the factory's files, so they share one size limit.
const maxFactoryFiles = 4 << 20

var (
	errNoPipelines = errors.New("has no pipelines")
	errFilesTooBig = fmt.Errorf("agents, prompts, scripts, skills and project overlays must add up to less than %d MiB", maxFactoryFiles>>20)
)

// A sourceKind is a directory of factory files. Named kinds hold one
// definition per file and report problems under their label. The rest are
// files that steps read, reported by path.
type sourceKind struct {
	// file is the one file of a kind that is a file at the factory's top,
	// which has no directory.
	file      string
	directory string
	// pattern matches the name of each file in directory. A nested kind has
	// none: its files are at any depth in the folders in directory.
	pattern string
	nested  bool
	label   string
	// carried files go into every run's control directory, so together
	// they stay under maxFactoryFiles.
	carried bool
}

func (k sourceKind) named() bool { return k.label != "" }

func (k sourceKind) holds(file string) bool {
	if k.nested {
		return strings.Contains(file, "/")
	}
	match, _ := filepath.Match(k.pattern, file)
	return match
}

func (k sourceKind) find(directory string) ([]string, error) {
	var paths []string
	if k.file != "" {
		_, err := os.Lstat(filepath.Join(directory, k.file))
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return []string{k.file}, err
	}
	if !k.nested {
		matches, err := filepath.Glob(filepath.Join(directory, k.directory, k.pattern))
		for _, match := range matches {
			paths = append(paths, k.directory+"/"+filepath.Base(match))
		}
		sort.Strings(paths)
		return paths, err
	}
	root := filepath.Join(directory, k.directory)
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		switch {
		case path == root && errors.Is(err, fs.ErrNotExist):
			return nil
		case err != nil || entry.IsDir():
			return err
		}
		// The walk only visits paths under root, so Rel cannot fail.
		file, _ := filepath.Rel(root, path)
		if file = filepath.ToSlash(file); k.holds(file) {
			paths = append(paths, k.directory+"/"+file)
		}
		return nil
	})
	return paths, err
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

func Load(directory string) (*Factory, error) {
	sources, err := ReadSources(directory)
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

// ReadSources reads a factory directory's files by path, refusing anything
// that is not a regular file under the size limit. It does not parse them, so
// a caller can compare files that do not load yet with the loaded Sources.
func ReadSources(directory string) (map[string]string, error) {
	sources := map[string]string{}
	total := 0
	for _, kind := range sourceKinds {
		paths, err := kind.find(directory)
		if err != nil {
			return nil, kind.problem(cmp.Or(kind.file, kind.directory), err)
		}
		for _, relative := range paths {
			if err := checkName(kind, relative); err != nil {
				return nil, err
			}
			body, err := readFile(filepath.Join(directory, filepath.FromSlash(relative)))
			if err != nil {
				return nil, kind.problem(relative, err)
			}
			if kind.carried {
				if total += len(body); total > maxFactoryFiles {
					return nil, errFilesTooBig
				}
			}
			sources[relative] = body
		}
	}
	return sources, nil
}

func checkName(kind sourceKind, relative string) error {
	base := filepath.Base(relative)
	if kind.named() && !validName.MatchString(strings.TrimSuffix(base, filepath.Ext(base))) {
		return kind.problem(relative, fmt.Errorf("invalid file name %q", base))
	}
	if kind == projectsKind {
		if _, _, err := overlayPath(relative); err != nil {
			return kind.problem(relative, err)
		}
		return nil
	}
	if kind.carried && !runnerv1.FilePath.MatchString(relative) {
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

// parse touches no disk.
func parse(sources map[string]string) (*Factory, error) {
	if err := checkSources(sources); err != nil {
		return nil, err
	}
	factory := &Factory{
		Pipelines: map[string]Pipeline{},
		Agents:    map[string]harness.Agent{},
		Files:     map[string]string{},
		Overlays:  map[string]map[string]string{},
		Sources:   maps.Clone(sources),
	}
	agentsProblem := eachSource(sources, agentsKind, func(name, body string) error {
		agent, err := harness.ParseAgent(name, body)
		if err != nil {
			return err
		}
		factory.Agents[name] = agent
		return nil
	})
	// A pipeline names its agents, so it is checked only once every agent
	// parses: one problem would cause the next.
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
		if kind != projectsKind {
			factory.Files[path] = body
			continue
		}
		// checkSources has checked the path.
		repo, shared, _ := overlayPath(path)
		if factory.Overlays[repo] == nil {
			factory.Overlays[repo] = map[string]string{}
		}
		factory.Overlays[repo][shared] = body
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

// checkSources refuses a path no directory of a factory holds, and a file over
// the size limit readFile enforces. Load never produces either, so only a
// stored snapshot can.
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
	return nil
}

// eachSource visits one kind's files in name order, the way a directory read
// would, and reports every file's problem under its path.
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
