package sources

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/harness"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/access"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/triggers"
)

const (
	scheduleInterval = 30 * time.Second
	scheduleCursor   = "schedule"
	schedulerName    = "schedule"
)

// RunOverrides holds optional per-run overrides for Schedule.RunNow.
// Empty fields fall back to the automation's saved configuration unless the
// corresponding Override* flag is set to explicitly clear the saved value.
type RunOverrides struct {
	Prompt             string
	Repo               string
	BaseBranch         string
	OverrideBaseBranch bool
	Pipeline           string
	Harness            string
	OverrideHarness    bool
	Model              string
	OverrideModel      bool
	RunsOn             []string
	OverrideRunsOn     bool
	Vars               map[string]string
	OverrideVars       bool
}

// Schedule starts automation jobs when their cron schedules come due.
type Schedule struct {
	Store *jobstore.Store
	// FactoryStore holds the automations created in the web app.
	FactoryStore *factory.Store
	// MayStart reports whether the user with that ID may start jobs now. An
	// automation saved in the web app starts jobs on its schedule only while
	// the user it acts for may.
	MayStart func(ctx context.Context, userID string) (bool, error)
	// Intake checks each job and starts it.
	Intake      *Intake
	Automations []factory.Automation
	Log         io.Writer
	// Interval is the time between checks.
	Interval time.Duration
	now      func() time.Time
	mu       sync.RWMutex
}

// SetAutomations replaces the file-based automations atomically.
func (s *Schedule) SetAutomations(automations []factory.Automation) {
	s.mu.Lock()
	s.Automations = slices.Clone(automations)
	s.mu.Unlock()
}

func (s *Schedule) fileAutomations() []factory.Automation {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return slices.Clone(s.Automations)
}

// HasFileAutomation reports whether name belongs to a file-based automation in
// factory/automations/*.md.
func (s *Schedule) HasFileAutomation(name string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, a := range s.Automations {
		if a.Name == name {
			return true
		}
	}
	return false
}

type resolvedAutomation struct {
	factory.Automation
	editable bool
	// createdBy is the ID of the user a saved automation acts for, who saved it
	// last, and empty for one that acts for no one.
	createdBy string
}

func (s *Schedule) allAutomations(ctx context.Context) ([]resolvedAutomation, error) {
	fileList := s.fileAutomations()
	seen := make(map[string]bool, len(fileList))
	all := make([]resolvedAutomation, 0, len(fileList))
	for _, a := range fileList {
		seen[a.Name] = true
		all = append(all, resolvedAutomation{Automation: a, editable: false})
	}
	if s.FactoryStore != nil {
		stored, err := s.FactoryStore.Automations(ctx)
		if err != nil {
			return nil, err
		}
		for _, a := range stored {
			if seen[a.Name] {
				continue
			}
			var cron *triggers.Cron
			if strings.TrimSpace(a.Schedule) != "" {
				tz := strings.TrimSpace(a.Timezone)
				if tz == "" {
					tz = "UTC"
				}
				parsed, err := triggers.ParseCron(a.Schedule, tz)
				if err != nil {
					fmt.Fprintf(s.Log, "jidoka: schedule: %s: %v\n", a.Name, err)
				} else {
					cron = parsed
				}
			}
			all = append(all, resolvedAutomation{
				Automation: factory.Automation{
					Name:       a.Name,
					Repo:       a.Repo,
					BaseBranch: a.BaseBranch,
					Pipeline:   a.Pipeline,
					Harness:    a.Harness,
					Model:      a.Model,
					RunsOn:     slices.Clone(a.RunsOn),
					Vars:       maps.Clone(a.Vars),
					Prompt:     a.Prompt,
					Cron:       cron,
				},
				editable:  true,
				createdBy: a.CreatedBy,
			})
		}
	}
	sort.Slice(all, func(i, j int) bool { return all[i].Name < all[j].Name })
	return all, nil
}

func NewSchedule(store *jobstore.Store, factoryStore *factory.Store, mayStart func(context.Context, string) (bool, error), automations []factory.Automation, log io.Writer) *Schedule {
	if log == nil {
		log = io.Discard
	}
	return &Schedule{Store: store, FactoryStore: factoryStore, MayStart: mayStart, Automations: automations, Log: log, Interval: scheduleInterval, now: time.Now}
}

// Run checks at once, then every interval until ctx ends.
func (s *Schedule) Run(ctx context.Context) {
	ticker := time.NewTicker(s.Interval)
	defer ticker.Stop()
	for {
		if err := s.Poll(ctx); err != nil && ctx.Err() == nil {
			fmt.Fprintf(s.Log, "jidoka: schedule: %v\n", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func source(automation factory.Automation) string { return "schedule:" + automation.Name }

// base is the time after which the next occurrence falls: the newest job's
// start, or when Jidoka first saw the file. Because a job moves it
// forward, missed occurrences collapse into one.
func (s *Schedule) base(ctx context.Context, automation factory.Automation) (time.Time, bool, error) {
	latest, err := s.Store.LatestJobBySource(ctx, source(automation))
	if err == nil {
		return latest.CreatedAt, true, nil
	}
	if !errors.Is(err, jobstore.ErrNotFound) {
		return time.Time{}, false, err
	}
	return s.Store.Cursor(ctx, scheduleCursor, automation.Name)
}

// Poll starts a job for each scheduled automation that is due. Manual-only
// automations (Cron == nil) and paused ones are skipped. An automation whose
// last job is still active starts nothing, and stays due until it ends.
func (s *Schedule) Poll(ctx context.Context) error {
	all, err := s.allAutomations(ctx)
	if err != nil {
		return err
	}
	var failures []error
	for _, automation := range all {
		if automation.Cron == nil {
			continue
		}
		paused, err := s.paused(ctx, automation)
		if err == nil && !paused {
			err = s.poll(ctx, automation)
		}
		if err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", automation.Name, err))
		}
	}
	return errors.Join(failures...)
}

// paused reports whether an automation's schedule starts no jobs, because the
// user it acts for may not start them now.
func (s *Schedule) paused(ctx context.Context, automation resolvedAutomation) (bool, error) {
	if automation.createdBy == "" {
		return false, nil
	}
	may, err := s.MayStart(ctx, automation.createdBy)
	return !may, err
}

func (s *Schedule) poll(ctx context.Context, automation resolvedAutomation) error {
	base, found, err := s.base(ctx, automation.Automation)
	if err != nil {
		return err
	}
	if !found {
		return s.Store.SetCursor(ctx, scheduleCursor, automation.Name, s.now())
	}
	occurrence := automation.Cron.Next(base)
	if occurrence.After(s.now()) {
		return nil
	}
	_, _, err = s.create(ctx, automation.Automation, schedulerName, automation.actsFor(), occurrence.UTC().Format(time.RFC3339), RunOverrides{})
	if access.Permanent(err) {
		// The audit log has it. The automation stays due, so it starts once
		// whoever it acts for has access again.
		return nil
	}
	return err
}

// actsFor is who the automation's scheduled jobs act for: whoever saved it last,
// or the operator for one in the factory's files or saved with a token made on
// the host.
func (a resolvedAutomation) actsFor() jobs.ActsFor {
	if a.createdBy == "" {
		return jobs.ActsForOperator
	}
	return jobs.ActsForUser(a.createdBy)
}

func (s *Schedule) create(ctx context.Context, automation factory.Automation, by string, actsFor jobs.ActsFor, occurrence string, overrides RunOverrides) (jobstore.Job, bool, error) {
	prompt := overrides.Prompt
	if prompt == "" {
		prompt = automation.Prompt
	}
	repo := overrides.Repo
	if repo == "" {
		repo = automation.Repo
	}
	canonical, connected, err := s.Intake.repository(ctx, repo)
	if err != nil {
		return jobstore.Job{}, false, err
	}
	if !connected {
		return jobstore.Job{}, false, invalid("repository %q is not connected", repo)
	}
	repo = canonical
	pipeline := overrides.Pipeline
	if pipeline == "" {
		pipeline = automation.Pipeline
	}
	baseBranch := automation.BaseBranch
	if overrides.OverrideBaseBranch {
		baseBranch = overrides.BaseBranch
	}
	if err := runnerv1.ValidateBaseBranch(baseBranch); err != nil {
		return jobstore.Job{}, false, invalid("%v", err)
	}
	baseHarness, baseModel := automation.Harness, automation.Model
	if overrides.OverrideHarness {
		baseHarness = overrides.Harness
		if !overrides.OverrideModel && overrides.Harness != automation.Harness {
			baseModel = ""
		}
	}
	if overrides.OverrideModel {
		baseModel = overrides.Model
	}
	harnessName, model := harness.MergeOverride(baseHarness, baseModel, overrides.Harness, overrides.Model)
	runsOn := automation.RunsOn
	if overrides.OverrideRunsOn {
		runsOn = overrides.RunsOn
	}
	vars := maps.Clone(automation.Vars)
	if overrides.OverrideVars {
		vars = maps.Clone(overrides.Vars)
	} else if overrides.Pipeline != "" && overrides.Pipeline != automation.Pipeline {
		vars = nil
	}
	if _, pipelines := s.Intake.pipelineConfig(); pipelines != nil {
		loadedPipeline, ok := pipelines(pipeline)
		if !ok {
			return jobstore.Job{}, false, invalid("pipeline %q does not exist", pipeline)
		}
		resolvedVars, err := loadedPipeline.ResolveVars(vars)
		if err != nil {
			return jobstore.Job{}, false, invalid("%v", err)
		}
		vars = resolvedVars
	}
	return s.Intake.Orchestrator.Start(ctx, jobstore.NewJob{
		Source:     source(automation),
		Origin:     jobstore.OriginSchedule,
		Repo:       repo,
		BaseBranch: baseBranch,
		Title:      automation.Name,
		Body:       prompt,
		Agent:      pipeline,
		Harness:    harnessName,
		Model:      model,
		RunsOn:     runsOn,
		Vars:       vars,
		CreatedBy:  by,
		ActsFor:    actsFor,
		SourceKey:  "schedule:" + automation.Name + ":" + occurrence,
	})
}

// RunNow starts an automation by hand. Non-empty fields in overrides apply to
// this run only, which acts for actsFor, who by is. If its last job is still
// active, it returns that job.
// The bool reports whether this call created one.
func (s *Schedule) RunNow(ctx context.Context, name, by string, actsFor jobs.ActsFor, overrides RunOverrides) (jobstore.Job, bool, error) {
	all, err := s.allAutomations(ctx)
	if err != nil {
		return jobstore.Job{}, false, err
	}
	for _, automation := range all {
		if automation.Name == name {
			return s.create(ctx, automation.Automation, by, actsFor, fmt.Sprintf("manual:%d", s.now().UnixNano()), overrides)
		}
	}
	return jobstore.Job{}, false, jobstore.ErrNotFound
}

// LastJob is an automation's newest job and what Jidoka last said on it.
type LastJob struct {
	jobstore.Job
	Outcome string `json:"outcome,omitempty"`
}

// AutomationStatus is one automation as the UI shows it.
type AutomationStatus struct {
	Name       string            `json:"name"`
	Repo       string            `json:"repo"`
	BaseBranch string            `json:"base_branch,omitempty"`
	Agent      string            `json:"agent"`
	Pipeline   string            `json:"pipeline"`
	Harness    string            `json:"harness,omitempty"`
	Model      string            `json:"model,omitempty"`
	RunsOn     []string          `json:"runs_on,omitempty"`
	Vars       map[string]string `json:"vars,omitempty"`
	Schedule   string            `json:"schedule"`
	Timezone   string            `json:"timezone"`
	NextDue    *time.Time        `json:"next_due,omitempty"`
	Prompt     string            `json:"prompt"`
	Editable   bool              `json:"editable"`
	// CreatedBy is the ID of the user a saved automation acts for.
	CreatedBy string `json:"created_by,omitempty"`
	// Paused says the schedule starts no jobs while that user may not start
	// them. A paused automation has no NextDue.
	Paused  bool     `json:"paused,omitempty"`
	LastJob *LastJob `json:"last_job,omitempty"`
}

// Status lists each automation with its next due time and last job.
func (s *Schedule) Status(ctx context.Context) ([]AutomationStatus, error) {
	all, err := s.allAutomations(ctx)
	if err != nil {
		return nil, err
	}
	statuses := make([]AutomationStatus, 0, len(all))
	for _, item := range all {
		automation := item.Automation
		status := AutomationStatus{
			Name:       automation.Name,
			Repo:       automation.Repo,
			BaseBranch: automation.BaseBranch,
			Agent:      automation.Pipeline,
			Pipeline:   automation.Pipeline,
			Harness:    automation.Harness,
			Model:      automation.Model,
			RunsOn:     slices.Clone(automation.RunsOn),
			Vars:       maps.Clone(automation.Vars),
			Prompt:     automation.Prompt,
			Editable:   item.editable,
			CreatedBy:  item.createdBy,
		}
		if automation.Cron != nil {
			status.Schedule = automation.Cron.Expression()
			status.Timezone = automation.Cron.Timezone()
			if status.Paused, err = s.paused(ctx, item); err != nil {
				return nil, err
			}
		}
		if automation.Cron != nil && !status.Paused {
			base, found, err := s.base(ctx, automation)
			if err != nil {
				return nil, err
			}
			if !found {
				base = s.now()
			}
			next := automation.Cron.Next(base)
			status.NextDue = &next
		}
		latest, err := s.Store.LatestJobBySource(ctx, source(automation))
		if err == nil {
			outcome, err := s.Store.LatestMessage(ctx, latest.ID)
			if err != nil {
				return nil, err
			}
			status.LastJob = &LastJob{Job: latest, Outcome: outcome}
		} else if !errors.Is(err, jobstore.ErrNotFound) {
			return nil, err
		}
		statuses = append(statuses, status)
	}
	return statuses, nil
}
