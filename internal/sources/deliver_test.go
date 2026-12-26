package sources

import (
	"testing"
	"time"

	"github.com/LeonBerner/tsune/internal/engine"
	"github.com/LeonBerner/tsune/internal/engine/enginetest"
	"github.com/LeonBerner/tsune/internal/factory/live"
	"github.com/LeonBerner/tsune/internal/forge/forgetest"
	jobstore "github.com/LeonBerner/tsune/internal/jobs/store"
	"github.com/LeonBerner/tsune/internal/tracker"
)

func newDeliverer(t *testing.T, store *jobstore.Store, clock func() time.Time, trackers ...tracker.Tracker) *engine.Engine {
	store.SetClock(clock)
	return enginetest.New(t, engine.Options{
		Store: store,
		Live:  &live.Settings{Forges: forgetest.New().Forges(), Trackers: trackers},
	})
}
