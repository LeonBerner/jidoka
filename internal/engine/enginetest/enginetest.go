// Package enginetest makes an engine that refuses nobody.
package enginetest

import (
	"context"
	"testing"

	"github.com/LeonBerner/jidoka/internal/engine"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/access"
	"github.com/LeonBerner/jidoka/internal/ship"
)

type Anyone struct{}

func (Anyone) Check(context.Context, access.Request) error { return nil }

func (Anyone) ReadFor(_ context.Context, _ jobs.ActsFor, repos []string) ([]string, error) {
	return repos, nil
}

func (Anyone) Credit(context.Context, jobs.ActsFor, string) (forge.Identity, error) {
	return forge.Identity{}, nil
}

// New lets anyone act and takes no command from a comment, unless the options say otherwise.
func New(t testing.TB, options engine.Options) *engine.Engine {
	t.Helper()
	if options.Access == nil {
		options.Access = Anyone{}
	}
	if options.Writer == nil {
		options.Writer = func(context.Context, forge.RepoRef, forge.Account, string, bool) (ship.Writer, error) {
			return ship.Writer{}, nil
		}
	}
	made, err := engine.New(options)
	if err != nil {
		t.Fatal(err)
	}
	return made
}
