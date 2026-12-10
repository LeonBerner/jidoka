package engine

import (
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/fleet"
)

// WaitingFor is what keeps every online runner from taking a job of this
// pipeline and job-level overrides. It is empty when an online runner can take
// one, when no runner is online, or when the pipeline is gone, since such a
// job is claimed only to fail.
func WaitingFor(loaded *factory.Factory, online []fleet.Runner, pipelineName, harnessName, model string, jobRunsOn []string) fleet.Needs {
	if loaded == nil {
		return fleet.Needs{}
	}
	pipeline, ok := loaded.Pipeline(pipelineName)
	if !ok {
		return fleet.Needs{}
	}
	return fleet.Lacking(online, fleet.Needs{
		Harnesses: loaded.Needs(pipeline.WithOverride(harnessName, model)),
		Labels:    EffectiveRunsOn(pipeline, jobRunsOn),
		Isolation: pipeline.Isolation,
	})
}
