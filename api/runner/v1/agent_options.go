package runnerv1

// AgentOptions are what a person can choose about how an agent runs. An empty option leaves the
// choice to the next layer below, and at last to the harness.
type AgentOptions struct {
	Harness string `json:"harness,omitempty" yaml:"harness"`
	Model   string `json:"model,omitempty" yaml:"model"`
	// Effort is how hard the agent's model thinks, and Advisor the model that it may consult.
	Effort  string `json:"effort,omitempty" yaml:"effort"`
	Advisor string `json:"advisor,omitempty" yaml:"advisor"`
}

// ReportedOptions are the AgentOptions that an agent ran with. A report always has the key of the
// harness, even when it is empty.
type ReportedOptions struct {
	Harness string `json:"harness"`
	Model   string `json:"model,omitempty"`
	Effort  string `json:"effort,omitempty"`
	Advisor string `json:"advisor,omitempty"`
}

// AgentOption is one option by its name, which is also its key in JSON and YAML. Value points into the
// options that it came from.
type AgentOption struct {
	Name  string
	Value *string
}

// EachOption returns the options in the order in which text names them.
func (o *AgentOptions) EachOption() []AgentOption {
	return []AgentOption{
		{"harness", &o.Harness},
		{"model", &o.Model},
		{"effort", &o.Effort},
		{"advisor", &o.Advisor},
	}
}
