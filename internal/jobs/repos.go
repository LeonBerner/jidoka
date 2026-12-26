package jobs

import "slices"

// Repos is the repositories a read may answer about. The zero value is none, so
// a read that nobody gave any answers with nothing.
type Repos struct {
	every      bool
	names      []string
	incomplete bool
}

func EveryRepo() Repos { return Repos{every: true} }

func OnlyRepos(names ...string) Repos { return Repos{names: names} }

// AsIncomplete is r without a repository that a forge gave no answer about.
func (r Repos) AsIncomplete() Repos {
	r.incomplete = true
	return r
}

func (r Repos) Incomplete() bool { return r.incomplete }

func (r Repos) Every() bool { return r.every }

func (r Repos) Names() []string { return slices.Clone(r.names) }

func (r Repos) Has(repo string) bool { return r.every || slices.Contains(r.names, repo) }

// In is what of r is in repo. An empty repo is all of r.
func (r Repos) In(repo string) Repos {
	switch {
	case repo == "":
		return r
	case r.Has(repo):
		return OnlyRepos(repo)
	}
	return Repos{}
}
