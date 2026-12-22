package factory

import (
	"fmt"
	"slices"
	"strings"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// agentStep is the command that parse makes of an `agent:` step.
const agentStep = "jidoka agent "

// resolveSendBack checks each gate's send_back_to. A gate without one goes back
// to the last agent step before it. When that step cannot take the job back,
// the gate has no way back, and the pipeline still loads.
func resolveSendBack(raw []rawStep, steps []runnerv1.Step) (map[string]string, error) {
	first := max(slices.IndexFunc(steps, isCheckout), 0) + 1
	targets := map[string]string{}
	for i, step := range raw {
		if step.gate == nil {
			continue
		}
		before := steps[:i]
		if step.gate.sendBackTo == "" {
			last := -1
			for at, candidate := range before {
				if strings.HasPrefix(candidate.Run, agentStep) {
					last = at
				}
			}
			if last >= first && triggerIn(before[last:]) == "" {
				targets[step.name] = before[last].Name
			}
			continue
		}
		refuse := func(why string) (map[string]string, error) {
			return nil, fmt.Errorf("step %s: gate send_back_to %q %s", step.name, step.gate.sendBackTo, why)
		}
		at := slices.IndexFunc(before, func(candidate runnerv1.Step) bool { return candidate.Name == step.gate.sendBackTo })
		switch {
		case at < 0:
			return refuse("is not a step before the gate")
		case at < first:
			return refuse("must come after checkout and the first step")
		case before[at].Run == "":
			return refuse("must be a step that runs a command or an agent")
		}
		if trigger := triggerIn(before[at:]); trigger != "" {
			return refuse(fmt.Sprintf("would run trigger step %s again and start its jobs twice", trigger))
		}
		targets[step.name] = step.gate.sendBackTo
	}
	return targets, nil
}

func triggerIn(steps []runnerv1.Step) string {
	if at := slices.IndexFunc(steps, func(step runnerv1.Step) bool { return step.Trigger != nil }); at >= 0 {
		return steps[at].Name
	}
	return ""
}
