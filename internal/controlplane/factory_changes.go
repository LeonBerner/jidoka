package controlplane

import (
	"context"
	"errors"
	"path/filepath"
	"strings"

	"connectrpc.com/connect"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/internal/factory"
)

const maxFactoryDiffBytes = 1 << 20

// Each process loaded the factory itself (ADR 0016).
var errSplitRoles = errors.New("the control plane runs as processes of separate roles, so a reload would reach only the one that answers: restart them to apply config.yaml and the factory")

func (a pipelineAPI) GetFactoryChanges(context.Context, *connect.Request[tsunev1.GetFactoryChangesRequest]) (*connect.Response[tsunev1.GetFactoryChangesResponse], error) {
	st := a.current.state.Load()
	if st.config.Path() == "" {
		return connect.NewResponse(&tsunev1.GetFactoryChangesResponse{}), nil
	}
	live := st.live.Factory
	if live == nil {
		live = &factory.Factory{}
	}
	response := &tsunev1.GetFactoryChangesResponse{RestartToApply: a.role != RoleAll}
	directory, err := st.config.Server.FactoryFolder()
	if err != nil {
		response.Problem = strings.ToValidUTF8(factory.WithoutDirectory(err, filepath.Dir(st.config.Server.Factory)), "\uFFFD")
		return connect.NewResponse(response), nil
	}
	onDisk, err := factory.ReadLayers(factory.Shipped(), directory)
	if err != nil {
		response.Problem = strings.ToValidUTF8(factory.WithoutDirectory(err, directory), "\uFFFD")
		return connect.NewResponse(response), nil
	}
	if response.Files = factoryFileChanges(live.Sources, onDisk.Sources); len(response.Files) == 0 {
		return connect.NewResponse(&tsunev1.GetFactoryChangesResponse{}), nil
	}
	candidate, err := a.engine.Candidate(onDisk.Sources)
	if err == nil {
		err = candidate.Factory.Validate(st.config.Server.EffectiveDefaultPipeline(), st.config.Repositories())
	}
	if err != nil {
		response.Problem = strings.ToValidUTF8(factory.WithoutDirectory(err, directory), "\uFFFD")
		return connect.NewResponse(response), nil
	}
	response.Candidate = candidate.Hash
	response.Pipelines = factory.Touched(live, candidate.Factory)
	return connect.NewResponse(response), nil
}

func factoryFileChanges(live, candidate map[string]string) []*tsunev1.FactoryFileChange {
	var changes []*tsunev1.FactoryFileChange
	left := maxFactoryDiffBytes
	for _, path := range sortedUnionKeys(live, candidate) {
		before, had := live[path]
		after, has := candidate[path]
		change := &tsunev1.FactoryFileChange{Path: path, Kind: tsunev1.FactoryFileChangeKind_FACTORY_FILE_CHANGE_KIND_CHANGED}
		switch {
		case had && has && before == after:
			continue
		case !had:
			change.Kind = tsunev1.FactoryFileChangeKind_FACTORY_FILE_CHANGE_KIND_ADDED
		case !has:
			change.Kind = tsunev1.FactoryFileChangeKind_FACTORY_FILE_CHANGE_KIND_REMOVED
		}
		diff := strings.ToValidUTF8(factory.UnifiedDiff("live/"+path, "candidate/"+path, before, after), "\uFFFD")
		if len(diff) <= left {
			change.Diff = diff
			left -= len(diff)
		} else {
			change.TooLarge = true
		}
		changes = append(changes, change)
	}
	return changes
}
