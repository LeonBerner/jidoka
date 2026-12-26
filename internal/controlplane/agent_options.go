package controlplane

import (
	"strings"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/internal/step/contract"
)

func optionsToAPI(options contract.AgentOptions) *tsunev1.AgentOptions {
	if options == (contract.AgentOptions{}) {
		return nil
	}
	return &tsunev1.AgentOptions{
		Harness: setOption(options.Harness),
		Model:   setOption(options.Model),
		Effort:  setOption(options.Effort),
		Advisor: setOption(options.Advisor),
	}
}

func setOption(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

func optionsOf(message *tsunev1.AgentOptions) contract.AgentOptions {
	return optionChangesOf(message).Apply(contract.AgentOptions{})
}

func optionChangesOf(message *tsunev1.AgentOptions) contract.AgentOptionChanges {
	if message == nil {
		return contract.AgentOptionChanges{}
	}
	return contract.AgentOptionChanges{
		Harness: trimmed(message.Harness),
		Model:   trimmed(message.Model),
		Effort:  trimmed(message.Effort),
		Advisor: trimmed(message.Advisor),
	}
}

func trimmed(value *string) *string {
	if value == nil {
		return nil
	}
	return new(strings.TrimSpace(*value))
}
