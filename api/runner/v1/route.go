package runnerv1

import (
	"encoding/json"
	"errors"
	"fmt"
)

// Route is how a run's agent said it did its work: the route.json it left in
// the control directory, read once the run's steps end, with the title of each
// name the core skill gives. A route.json that is not valid leaves only
// Invalid, which says why.
type Route struct {
	// Playbook names the core skill's playbook the agent followed.
	Playbook      string `json:"playbook,omitempty"`
	PlaybookTitle string `json:"playbook_title,omitempty"`
	// Reason says why that playbook fit the job.
	Reason string `json:"reason,omitempty"`
	// Principles are the principles that changed a decision, in the agent's order.
	Principles []RoutePrinciple `json:"principles,omitempty"`
	// Checks are the commands the agent ran to check its work.
	Checks []string `json:"checks,omitempty"`
	// Invalid says why route.json is not valid. It is empty for a route that is.
	Invalid string `json:"invalid,omitempty"`
}

// RoutePrinciple is one principle of the core skill, by name and title.
type RoutePrinciple struct {
	Name  string `json:"name"`
	Title string `json:"title"`
}

// Validate reports a route no runner could have read: one that names no
// playbook and gives no reason it is not valid, one that does both, or one
// larger than the control file it came from.
func (r Route) Validate() error {
	if (r.Playbook == "") == (r.Invalid == "") {
		return errors.New("a route names its playbook or says why it is not valid, and not both")
	}
	body, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if len(body) > MaxControlFileBytes {
		return fmt.Errorf("the route is larger than %d bytes", MaxControlFileBytes)
	}
	return nil
}
