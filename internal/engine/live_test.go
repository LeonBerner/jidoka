package engine_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/engine"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/factory/live"
	"github.com/LeonBerner/jidoka/internal/factory/live/livetest"
	"github.com/LeonBerner/jidoka/internal/forge"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

func settingsOf(e *engine.Engine) *livetest.Settings { return e.Live.(*livetest.Settings) }

func factoryOf(e *engine.Engine) *factory.Factory { return e.Live.Settings().Factory }

func setFactory(e *engine.Engine, loaded *factory.Factory) {
	settingsOf(e).Change(func(s *live.Settings) { s.Factory = loaded })
}

func setForges(e *engine.Engine, forges forge.Forges) {
	settingsOf(e).Change(func(s *live.Settings) { s.Forges = forges })
}

func setStewardRetries(e *engine.Engine, retries int) {
	settingsOf(e).Change(func(s *live.Settings) { s.StewardRetries = retries })
}

func setQueueTimeout(e *engine.Engine, timeout time.Duration) {
	settingsOf(e).Change(func(s *live.Settings) { s.QueueTimeout = timeout })
}

func setAutoMerge(e *engine.Engine, repo string, on bool) {
	settingsOf(e).SetProject(repo, func(p *factory.Project) { p.AutoMerge = on })
}

func setHome(e *engine.Engine, home string, repos ...string) {
	for _, repo := range repos {
		settingsOf(e).SetProject(repo, func(p *factory.Project) { p.Home = home })
	}
}

func reload(e *engine.Engine, loaded *factory.Factory, runTimeout time.Duration, handle string) {
	settingsOf(e).Change(func(s *live.Settings) { s.Factory, s.RunTimeout, s.Handle = loaded, runTimeout, handle })
}

func mergingProjects() factory.Projects {
	merging := factory.Project{Repo: "owner/repo", Listed: true}
	merging.AutoMerge = true
	return factory.Projects{merging}
}

func TestAReloadWhileRunsAreClaimedGivesEachRunOneWholeFactory(t *testing.T) {
	factories := map[string]*factory.Factory{
		"bot-one": loadSources(t, sourcesWith(quickPipeline, "rules of bot-one")),
		"bot-two": loadSources(t, sourcesWith(quickPipeline, "rules of bot-two")),
	}
	timeouts := map[string]time.Duration{"bot-one": 30 * time.Minute, "bot-two": 5 * time.Minute}
	e := newSnapshotEngine(t, factories["bot-one"])
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			for _, handle := range []string{"bot-two", "bot-one"} {
				select {
				case <-stop:
					return
				default:
					reload(e, factories[handle], timeouts[handle], handle)
				}
			}
		}
	}()
	for index := range 20 {
		claimed := newJob(t, e, jobstore.NewJob{Title: fmt.Sprintf("job %d", index)})
		run := assignRun(t, e)
		if run.JobID != claimed.ID || run.Files["prompts/rules.md"] != "rules of "+run.GitName || run.TimeoutMillis != timeouts[run.GitName].Milliseconds() {
			t.Fatalf("run = %+v, want the rules, the handle and the timeout of one reload", run)
		}
	}
	close(stop)
	<-stopped
}
