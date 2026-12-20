package jobs

import "strings"

// ActsFor names an account by an ID, never by a login, because a login can
// change hands. The zero value is nobody known, who may do nothing.
type ActsFor string

// Nothing on a forge says who ActsForOperator is, so the forge is not asked.
const ActsForOperator ActsFor = "operator"

const (
	actsForUser    = "user:"
	actsForApp     = "app:"
	actsForTracker = "tracker:"
)

func ActsForUser(id string) ActsFor { return ActsFor(actsForUser + id) }

func ActsForApp(host, id string) ActsFor { return ActsFor(actsForApp + host + "/" + id) }

func ActsForTracker(name string) ActsFor { return ActsFor(actsForTracker + name) }

func (a ActsFor) User() (string, bool) {
	return cut(a, actsForUser)
}

func (a ActsFor) App() (host, id string, ok bool) {
	rest, _ := cut(a, actsForApp)
	host, id, _ = strings.Cut(rest, "/")
	if host == "" || id == "" {
		return "", "", false
	}
	return host, id, true
}

func (a ActsFor) Tracker() (string, bool) {
	return cut(a, actsForTracker)
}

func cut(a ActsFor, prefix string) (string, bool) {
	rest, ok := strings.CutPrefix(string(a), prefix)
	if !ok || rest == "" {
		return "", false
	}
	return rest, true
}
