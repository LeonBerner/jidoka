package controlplane

import (
	"context"
	"errors"
	"path/filepath"
	"strings"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/factory"
)

// maxFactoryDiffBytes caps the diffs GetFactoryChanges answers with. The
// factory's files add up to a few MiB, and a person reads a diff, so a file
// whose diff would pass the cap is named without it.
const maxFactoryDiffBytes = 1 << 20

// errSplitRoles refuses what a process of one role cannot do for the whole
// control plane: each process loaded the factory itself (ADR 0016).
var errSplitRoles = errors.New("the control plane runs as processes of separate roles, so a reload would reach only the one that answers: restart them to apply config.yaml and the factory")

// GetFactoryChanges compares the factory directory, the candidate factory,
// with the factory this process runs.
func (a pipelineAPI) GetFactoryChanges(context.Context, *connect.Request[jidokav1.GetFactoryChangesRequest]) (*connect.Response[jidokav1.GetFactoryChangesResponse], error) {
	st := a.server.state()
	if st.config.Path() == "" {
		return connect.NewResponse(&jidokav1.GetFactoryChangesResponse{}), nil
	}
	live := st.factory
	if live == nil {
		live = &factory.Factory{}
	}
	directory := st.config.Server.Factory
	response := &jidokav1.GetFactoryChangesResponse{RestartToApply: a.role != RoleAll}
	sources, err := factory.ReadSources(directory)
	if err != nil {
		response.Problem = withoutDirectory(err, directory)
		return connect.NewResponse(response), nil
	}
	if response.Files = factoryFileChanges(live.Sources, sources); len(response.Files) == 0 {
		return connect.NewResponse(&jidokav1.GetFactoryChangesResponse{}), nil
	}
	candidate, err := a.server.engine.Candidate(sources)
	if err != nil {
		response.Problem = withoutDirectory(err, directory)
		return connect.NewResponse(response), nil
	}
	response.Candidate = candidate.Hash
	response.Pipelines = factory.Touched(live, candidate.Factory)
	return connect.NewResponse(response), nil
}

// withoutDirectory is a factory file's problem without the factory's path on
// this machine, which is not a reader's business: the path inside the factory
// says which file it is.
func withoutDirectory(err error, directory string) string {
	return strings.ReplaceAll(err.Error(), filepath.Clean(directory)+string(filepath.Separator), "")
}

// factoryFileChanges lists each file that differs between live and candidate,
// by path, with its diff while the diffs fit maxFactoryDiffBytes.
func factoryFileChanges(live, candidate map[string]string) []*jidokav1.FactoryFileChange {
	var changes []*jidokav1.FactoryFileChange
	left := maxFactoryDiffBytes
	for _, path := range sortedUnionKeys(live, candidate) {
		before, had := live[path]
		after, has := candidate[path]
		change := &jidokav1.FactoryFileChange{Path: path, Kind: jidokav1.FactoryFileChangeKind_FACTORY_FILE_CHANGE_KIND_CHANGED}
		switch {
		case had && has && before == after:
			continue
		case !had:
			change.Kind = jidokav1.FactoryFileChangeKind_FACTORY_FILE_CHANGE_KIND_ADDED
		case !has:
			change.Kind = jidokav1.FactoryFileChangeKind_FACTORY_FILE_CHANGE_KIND_REMOVED
		}
		if diff := factory.UnifiedDiff("live/"+path, "candidate/"+path, before, after); len(diff) <= left {
			change.Diff = diff
			left -= len(diff)
		} else {
			change.TooLarge = true
		}
		changes = append(changes, change)
	}
	return changes
}
