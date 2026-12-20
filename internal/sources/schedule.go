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

// Empty fields fall back to the automation's saved configuration, unless the
// corresponding Override* flag is set to clear the saved value.
type RunOverrides struct {
	Prompt             string
	Repo               string
	BaseBranch         string
	OverrideBaseBranch bool
	Pipeline           string
	harness.Override
	OverrideHarness bool
	OverrideModel   bool
	OverrideEffort  bool
	OverrideAdvisor bool
	RunsOn          []string
	OverrideRunsOn  bool
	Vars            map[string]string
	OverrideVars    bool
}

type Schedule struct {
	Store        *jobstore.Store
	FactoryStore *factory.Store
	// MayStart reports whether the user with that ID may start jobs now. An
	// automation saved in the web app starts jobs on its schedule only while the
	// user it acts for may.
	MayStart    func(ctx context.Context, userID string) (bool, error)
	Intake      *Intake
	Automations []factory.Automation
	Log         io.Writer
	Interval    time.Duration
	now         func() time.Time
	mu          sync.RWMutex
}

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
					Name:        a.Name,
					Repo:        a.Repo,
					BaseBranch:  a.BaseBranch,
					Pipeline:    a.Pipeline,
					Override:    a.Override,
					RunsOn:      slices.Clone(a.RunsOn),
					Vars:        maps.Clone(a.Vars),
					Prompt:      a.Prompt,
					Cron:        cron,
					Budget:      a.Budget,
					DailyBudget: a.DailyBudget,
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

// actsFor is who the automation's scheduled jobs act for. That is whoever saved
// it last, or the operator for an automation in the factory's files. It is also
// the operator for one saved with a token made on the host.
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
	base := automation.Override
	if overrides.OverrideHarness && overrides.Harness != base.Harness {
		// The rest named the last harness's model, effort and advisor.
		base = harness.Override{Harness: overrides.Harness}
	}
	if overrides.OverrideModel {
		base.Model = overrides.Model
	}
	if overrides.OverrideEffort {
		base.Effort = overrides.Effort
	}
	if overrides.OverrideAdvisor {
		base.Advisor = overrides.Advisor
	}
	override := harness.MergeOverride(base, overrides.Override)
	if err := harness.ValidateOverride(override); err != nil {
		return jobstore.Job{}, false, invalid("%v", err)
	}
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
		if err := loadedPipeline.CheckOverride(override); err != nil {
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
		Override:   override,
		RunsOn:     runsOn,
		Vars:       vars,
		CreatedBy:  by,
		ActsFor:    actsFor,
		SourceKey:  "schedule:" + automation.Name + ":" + occurrence,
		Budget:     automation.Budget,
	})
}

// Overrides apply to this run only, which acts for actsFor, who by is. If the
// automation's last job is still active, RunNow returns that job. The bool
// reports whether this call created one.
func (s *Schedule) RunNow(ctx context.Context, name, by string, actsFor jobs.ActsFor, overrides RunOverrides) (jobstore.Job, bool, error) {
	automation, err := s.Automation(ctx, name)
	if err != nil {
		return jobstore.Job{}, false, err
	}
	return s.create(ctx, automation, by, actsFor, fmt.Sprintf("manual:%d", s.now().UnixNano()), overrides)
}

// Automation is the automation with that name, from a file or saved.
func (s *Schedule) Automation(ctx context.Context, name string) (factory.Automation, error) {
	all, err := s.allAutomations(ctx)
	if err != nil {
		return factory.Automation{}, err
	}
	for _, automation := range all {
		if automation.Name == name {
			return automation.Automation, nil
		}
	}
	return factory.Automation{}, jobstore.ErrNotFound
}

type LastJob struct {
	jobstore.Job
	Outcome string `json:"outcome,omitempty"`
}

type AutomationStatus struct {
	Name       string `json:"name"`
	Repo       string `json:"repo"`
	BaseBranch string `json:"base_branch,omitempty"`
	Agent      string `json:"agent"`
	Pipeline   string `json:"pipeline"`
	harness.Override
	RunsOn   []string          `json:"runs_on,omitempty"`
	Vars     map[string]string `json:"vars,omitempty"`
	Schedule string            `json:"schedule"`
	Timezone string            `json:"timezone"`
	NextDue  *time.Time        `json:"next_due,omitempty"`
	Prompt   string            `json:"prompt"`
	Editable bool              `json:"editable"`
	// CreatedBy is the ID of the user a saved automation acts for.
	CreatedBy string `json:"created_by,omitempty"`
	// Paused says the schedule starts no jobs while that user may not start
	// them. A paused automation has no NextDue.
	Paused  bool     `json:"paused,omitempty"`
	LastJob *LastJob `json:"last_job,omitempty"`
	// Budget and DailyBudget are as on factory.Automation.
	Budget      *runnerv1.Budget `json:"budget,omitempty"`
	DailyBudget *runnerv1.Budget `json:"daily_budget,omitempty"`
}

func (s *Schedule) Status(ctx context.Context) ([]AutomationStatus, error) {
	all, err := s.allAutomations(ctx)
	if err != nil {
		return nil, err
	}
	statuses := make([]AutomationStatus, 0, len(all))
	for _, item := range all {
		automation := item.Automation
		status := AutomationStatus{
			Name:        automation.Name,
			Repo:        automation.Repo,
			BaseBranch:  automation.BaseBranch,
			Agent:       automation.Pipeline,
			Pipeline:    automation.Pipeline,
			Override:    automation.Override,
			RunsOn:      slices.Clone(automation.RunsOn),
			Vars:        maps.Clone(automation.Vars),
			Prompt:      automation.Prompt,
			Editable:    item.editable,
			CreatedBy:   item.createdBy,
			Budget:      automation.Budget,
			DailyBudget: automation.DailyBudget,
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
