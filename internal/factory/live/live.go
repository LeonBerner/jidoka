// Package live is what config.yaml and the factory say now.
package live

import (
	"context"
	"errors"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/tracker"
)

// Settings never change after they are made. A reload makes new ones.
type Settings struct {
	Factory         *factory.Factory
	DefaultPipeline string
	RunTimeout      time.Duration
	// Zero waits without limit.
	QueueTimeout time.Duration
	Handle       string
	// Zero turns off automatic PR Steward retries.
	StewardRetries int
	Forges         forge.Forges
	Trackers       []tracker.Tracker
	// Projects are the ones that config.yaml lists.
	Projects factory.Projects
}

// Reader gives the settings of now, so ask it again for each piece of work.
type Reader interface {
	Settings() *Settings
}

// Saved reads what people set in the web app. It is asked at each use, because
// another replica can change it.
type Saved interface {
	Projects(ctx context.Context) ([]factory.Project, error)
	Automation(ctx context.Context, name string) (factory.SavedAutomation, error)
}

func (s *Settings) Settings() *Settings { return s }

func (s *Settings) Pipeline(name string) (factory.Pipeline, bool) {
	if s.Factory == nil {
		return factory.Pipeline{}, false
	}
	return s.Factory.Pipeline(name)
}

func (s *Settings) Automations() []factory.Automation {
	if s.Factory == nil {
		return nil
	}
	return s.Factory.Automations
}

// AllProjects are the projects of config.yaml and of the web app.
func (s *Settings) AllProjects(ctx context.Context, saved Saved) (factory.Projects, error) {
	if saved == nil {
		return s.Projects, nil
	}
	added, err := saved.Projects(ctx)
	if err != nil {
		return nil, err
	}
	return s.Projects.With(added), nil
}

// AutomationBudget is nil for an automation that nobody has any more.
func (s *Settings) AutomationBudget(ctx context.Context, saved Saved, name string) (*runnerv1.Budget, error) {
	for _, automation := range s.Automations() {
		if automation.Name == name {
			return automation.DailyBudget, nil
		}
	}
	if saved == nil {
		return nil, nil
	}
	found, err := saved.Automation(ctx, name)
	if errors.Is(err, factory.ErrNotFound) {
		return nil, nil
	}
	return found.DailyBudget, err
}
