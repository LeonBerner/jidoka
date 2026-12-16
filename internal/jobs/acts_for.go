package jobs

import "strings"

// ActsFor is who a job acts for: the person, app or tracker whose permission on
// the forge decides what the job may do. It names an account by an ID, never a
// login, which can change hands. The zero value is nobody known, who may do
// nothing.
type ActsFor string

// ActsForOperator is whoever runs Jidoka itself: a token made on the host, or an
// automation in the factory's files. Nothing on a forge says who that is, so the
// forge is not asked.
const ActsForOperator ActsFor = "operator"

const (
	actsForUser    = "user:"
	actsForApp     = "app:"
	actsForTracker = "tracker:"
)

// ActsForUser is the team member with that ID.
func ActsForUser(id string) ActsFor { return ActsFor(actsForUser + id) }

// ActsForApp is the app whose bot account on host has that ID.
func ActsForApp(host, id string) ActsFor { return ActsFor(actsForApp + host + "/" + id) }

// ActsForTracker is a tracker with a list of its own of who may send work, such
// as linear, whose users have no account on the forge.
func ActsForTracker(name string) ActsFor { return ActsFor(actsForTracker + name) }

// User is the ID of the team member a is, if a is one.
func (a ActsFor) User() (string, bool) {
	return cut(a, actsForUser)
}

// App is the host and account ID of the app a is, if a is one.
func (a ActsFor) App() (host, id string, ok bool) {
	rest, _ := cut(a, actsForApp)
	host, id, _ = strings.Cut(rest, "/")
	if host == "" || id == "" {
		return "", "", false
	}
	return host, id, true
}

// Tracker is the name of the tracker a is, if a is one.
func (a ActsFor) Tracker() (string, bool) {
	return cut(a, actsForTracker)
}

// cut is what follows prefix, and empty when a is of another kind.
func cut(a ActsFor, prefix string) (string, bool) {
	rest, ok := strings.CutPrefix(string(a), prefix)
	if !ok || rest == "" {
		return "", false
	}
	return rest, true
}
