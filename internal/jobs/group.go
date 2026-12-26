package jobs

// Group is what a job needs next. Each interface shows the group and has no rule of its own.
type Group string

const (
	GroupNeedsPerson Group = "needs_person"
	GroupFailed      Group = "failed"
	GroupWorking     Group = "working"
	GroupEnded       Group = "ended"
)

// GroupOf is the group of a job in state. Only a job with a pull request can wait for checks.
func GroupOf(state State, waitsForChecks bool) Group {
	switch state {
	case Waiting:
		return GroupNeedsPerson
	case PRReady:
		if waitsForChecks {
			return GroupWorking
		}
		return GroupNeedsPerson
	case Working:
		return GroupWorking
	case Done, Cancelled:
		return GroupEnded
	default:
		return GroupFailed
	}
}
