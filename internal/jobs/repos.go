package jobs

import "slices"

// Repos is the repositories a read may answer about. The zero value is none, so
// a read that nobody gave any answers with nothing.
type Repos struct {
	every bool
	names []string
}

func EveryRepo() Repos { return Repos{every: true} }

func OnlyRepos(names ...string) Repos { return Repos{names: names} }

// Every reports whether it is every repository, and Names then is empty.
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
