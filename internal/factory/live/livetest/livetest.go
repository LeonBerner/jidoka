// Package livetest gives a test live settings that it can change.
package livetest

import (
	"slices"
	"strings"
	"sync/atomic"

	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/factory/live"
)

type Settings struct{ now atomic.Pointer[live.Settings] }

func New(settings live.Settings) *Settings {
	s := &Settings{}
	s.now.Store(&settings)
	return s
}

func (s *Settings) Settings() *live.Settings { return s.now.Load() }

func (s *Settings) Change(change func(*live.Settings)) {
	next := *s.now.Load()
	change(&next)
	s.now.Store(&next)
}

// SetProject changes the project of repo, or lists it.
func (s *Settings) SetProject(repo string, set func(*factory.Project)) {
	s.Change(func(next *live.Settings) {
		next.Projects = slices.Clone(next.Projects)
		index := slices.IndexFunc(next.Projects, func(p factory.Project) bool { return strings.EqualFold(p.Repo, repo) })
		if index < 0 {
			index, next.Projects = len(next.Projects), append(next.Projects, factory.Project{Repo: repo, Listed: true})
		}
		set(&next.Projects[index])
	})
}
