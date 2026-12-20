package sources

import (
	"time"

	"github.com/LeonBerner/jidoka/internal/engine"
	"github.com/LeonBerner/jidoka/internal/forge/forgetest"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/tracker"
)

func newDeliverer(store *jobstore.Store, clock func() time.Time, trackers ...tracker.Tracker) *engine.Engine {
	return engine.New(engine.Options{
		Store:    store,
		Forges:   forgetest.New().Forges(),
		Clock:    clock,
		Trackers: func() []tracker.Tracker { return trackers },
	})
}
