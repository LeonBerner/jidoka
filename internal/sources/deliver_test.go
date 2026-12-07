package sources

import (
	"time"

	"github.com/LeonBerner/jidoka/internal/engine"
	"github.com/LeonBerner/jidoka/internal/forge/forgetest"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/tracker"
)

// newDeliverer is the engine a test runs after each poll, so the tracker hears what its jobs owe
// it as it does in the control plane. clock is the time of the test.
func newDeliverer(store *jobstore.Store, clock func() time.Time, trackers ...tracker.Tracker) *engine.Engine {
	return engine.New(engine.Options{
		Store:    store,
		Forges:   forgetest.New().Forges(),
		Clock:    clock,
		Trackers: func() []tracker.Tracker { return trackers },
	})
}
