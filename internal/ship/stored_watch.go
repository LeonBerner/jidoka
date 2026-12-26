package ship

import (
	"encoding/json"
	"strings"
)

// StoredWatchWaits says whether the watch that a job stores will merge its pull request once the checks
// pass. An empty watch, one that is not valid and one with a hold leave the pull request to a person.
func StoredWatchWaits(stored string) bool {
	stored = strings.TrimSpace(stored)
	if stored == "" || stored[0] != '{' {
		return false
	}
	var watch Watch
	if err := json.Unmarshal([]byte(stored), &watch); err != nil {
		return false
	}
	return watch.Hold == ""
}
