package controlplane

import (
	"context"
	"errors"
	"slices"
	"strings"
)

var errConfigProjectAutoMerge = errors.New("this repository is listed in config.yaml; set auto_merge under projects there")

// projectAutoMerge says whether Jidoka may merge repository's pull requests. As
// with caps, config.yaml decides for the repositories it lists, and Settings
// for those added in the web app. A repository that is no longer a project is
// in observe mode.
func (s *Server) projectAutoMerge(ctx context.Context, repository string) (bool, error) {
	cfg := s.state().config
	same := func(name string) bool { return strings.EqualFold(name, repository) }
	listed := cfg.Repositories()
	if index := slices.IndexFunc(listed, same); index >= 0 {
		return cfg.Projects[listed[index]].AutoMerge, nil
	}
	added, err := s.factoryStore.Projects(ctx)
	if err != nil {
		return false, err
	}
	for _, project := range added {
		if same(project.Repo) {
			return project.AutoMerge, nil
		}
	}
	return false, nil
}
