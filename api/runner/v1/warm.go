package runnerv1

import "regexp"

// Warm asks a runner to start a run from a copy of its project's warm
// workspace. That is the workspace and home that its setup left at the
// default branch. A
// runner that keeps none for Key builds one first. A run never needs one to
// succeed: a setup that fails leaves the run to start empty.
type Warm struct {
	// Key names the warm workspace: the hex SHA-256 of the repository, the
	// setup file and the files it lists as its key. A new key builds a new
	// one.
	Key string `json:"key"`
	// Commit is the default branch's tip the key was read at. A build clones
	// Repository at it.
	Commit string `json:"commit"`
	// Run is the setup, a shell script. It runs with none of the run's
	// secrets.
	Run string `json:"run"`
}

var validWarmKey = regexp.MustCompile(`^[0-9a-f]{64}$`)

// ValidWarmKey reports whether key is a hex SHA-256, so a runner can name a
// directory with it.
func ValidWarmKey(key string) bool { return validWarmKey.MatchString(key) }

// WarmOutcome is how a run whose request had Warm started.
type WarmOutcome string

const (
	// WarmHit started from a copy of a warm workspace the runner kept.
	WarmHit WarmOutcome = "hit"
	// WarmBuilt started from a copy of a warm workspace the runner built for
	// this run.
	WarmBuilt WarmOutcome = "built"
	// WarmCold started empty: the setup failed, or what it left did not pass
	// the runner's checks.
	WarmCold WarmOutcome = "cold"
)
