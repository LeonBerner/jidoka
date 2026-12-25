package sources

import (
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/engine"
	"github.com/LeonBerner/jidoka/internal/engine/enginetest"
	"github.com/LeonBerner/jidoka/internal/factory/live"
	"github.com/LeonBerner/jidoka/internal/forge/forgetest"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/tracker"
)

func newDeliverer(t *testing.T, store *jobstore.Store, clock func() time.Time, trackers ...tracker.Tracker) *engine.Engine {
	store.SetClock(clock)
	return enginetest.New(t, engine.Options{
		Store: store,
		Live:  &live.Settings{Forges: forgetest.New().Forges(), Trackers: trackers},
	})
}
