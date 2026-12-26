package factory

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	"github.com/LeonBerner/tsune/internal/forge"
)

// overlayPath takes <repo> as Tsune stores it: owner/name on github.com, and
// host/owner/name elsewhere.
func overlayPath(relative string) (repo, shared string, err error) {
	parts := strings.Split(strings.TrimPrefix(relative, projectsKind.directory+"/"), "/")
	size := 2
	if forge.ValidHost(parts[0]) {
		size = 3
	}
	if len(parts) <= size {
		return "", "", errNotOverlaid
	}
	repo, shared = strings.Join(parts[:size], "/"), strings.Join(parts[size:], "/")
	ref, err := forge.ParseRepo(repo)
	switch {
	case err != nil:
		return "", "", err
	case ref.String() != repo:
		return "", "", fmt.Errorf("the repository %s is stored as %s, so its overlay goes in %s/%s/", repo, ref, projectsKind.directory, ref)
	}
	if kind, ok := kindOf(shared); !ok || (kind != promptsKind && kind != skillsKind) || !runnerv1.FilePath.MatchString(shared) {
		return "", "", errNotOverlaid
	}
	return repo, shared, nil
}

var errNotOverlaid = fmt.Errorf("is not a project overlay file: a project overlays only %s/<name>.md and %s/<skill>/", promptsKind.directory, skillsKind.directory)

func (f *Factory) FilesFor(repo string) map[string]string {
	var overlay map[string]string
	for project, files := range f.Overlays {
		if strings.EqualFold(project, repo) {
			overlay = files
		}
	}
	if overlay == nil {
		return f.Files
	}
	replaced := map[string]bool{}
	for path := range overlay {
		if folder, ok := skillFolder(path); ok {
			replaced[folder] = true
		}
	}
	files := make(map[string]string, len(f.Files)+len(overlay))
	for path, body := range f.Files {
		if folder, ok := skillFolder(path); !ok || !replaced[folder] {
			files[path] = body
		}
	}
	for path, body := range overlay {
		if shared, ok := files[path]; ok {
			body = strings.TrimRight(shared, "\n") + "\n\n" + body
		}
		files[path] = body
	}
	return files
}

func skillFolder(path string) (string, bool) {
	rest, ok := strings.CutPrefix(path, skillsKind.directory+"/")
	if !ok {
		return "", false
	}
	name, _, _ := strings.Cut(rest, "/")
	return skillsKind.directory + "/" + name + "/", true
}

func (f *Factory) overlaidProjects() ([]string, error) {
	projects := slices.SortedFunc(maps.Keys(f.Overlays), func(a, b string) int {
		return cmp.Or(strings.Compare(strings.ToLower(a), strings.ToLower(b)), strings.Compare(a, b))
	})
	for index := 1; index < len(projects); index++ {
		if strings.EqualFold(projects[index-1], projects[index]) {
			return nil, fmt.Errorf("%s/%s and %s/%s overlay one repository: keep one", projectsKind.directory, projects[index-1], projectsKind.directory, projects[index])
		}
	}
	return projects, nil
}

func (f *Factory) checkOverlayCase(project string) error {
	return checkCase(slices.Collect(maps.Keys(f.FilesFor(project))), func(path string) string {
		if _, found := f.Overlays[project][path]; found {
			return projectsKind.directory + "/" + project + "/" + path
		}
		return path
	})
}

func (f *Factory) checkOverlays() error {
	projects, err := f.overlaidProjects()
	if err != nil {
		return err
	}
	var problems []error
	for _, project := range projects {
		problems = append(problems, f.checkOverlayCase(project))
		for _, problem := range CheckSkills(f.FilesFor(project)) {
			problems = append(problems, fmt.Errorf("project %s: %w", project, problem))
		}
	}
	return errors.Join(problems...)
}
