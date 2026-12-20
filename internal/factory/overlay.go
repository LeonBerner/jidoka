package factory

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/forge"
)

// overlayPath splits the path of a file in projects/ into the repository
// whose project overlay holds it and the shared path it overlays.
// projects/<repo>/prompts/<name>.md overlays prompts/<name>.md, and
// projects/<repo>/skills/<skill>/<file> a file of skills/<skill>/. <repo> is
// the repository as Jidoka stores it: owner/name on github.com, and
// host/owner/name elsewhere. So a first part that is a host, such as
// codeberg.org, makes it three parts long.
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

// FilesFor is the files a run of a job on repo carries: Files, with repo's
// project overlay applied. A prompt in the overlay is appended to the shared
// prompt of the same name, after a blank line. A skill in it takes the place
// of the shared skill of the same name, folder and all. Whatever else it
// holds is added. A repository's case does not matter, as it does not on a
// forge.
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

// skillFolder is the folder of the skill path is in, such as skills/core/.
func skillFolder(path string) (string, bool) {
	rest, ok := strings.CutPrefix(path, skillsKind.directory+"/")
	if !ok {
		return "", false
	}
	name, _, _ := strings.Cut(rest, "/")
	return skillsKind.directory + "/" + name + "/", true
}

// checkOverlays reports two project overlays that name one repository in
// different case. Then it reports each skill that does not work in a project
// once its overlay is applied. The shared skills already passed CheckSkills.
func (f *Factory) checkOverlays() error {
	projects := slices.SortedFunc(maps.Keys(f.Overlays), func(a, b string) int {
		return cmp.Or(strings.Compare(strings.ToLower(a), strings.ToLower(b)), strings.Compare(a, b))
	})
	for index := 1; index < len(projects); index++ {
		if strings.EqualFold(projects[index-1], projects[index]) {
			return fmt.Errorf("%s/%s and %s/%s overlay one repository: keep one", projectsKind.directory, projects[index-1], projectsKind.directory, projects[index])
		}
	}
	var problems []error
	for _, project := range projects {
		for _, problem := range CheckSkills(f.FilesFor(project)) {
			problems = append(problems, fmt.Errorf("project %s: %w", project, problem))
		}
	}
	return errors.Join(problems...)
}
