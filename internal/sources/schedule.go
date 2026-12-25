package sources

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/access"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/step/contract"
)

const (
	scheduleInterval = 30 * time.Second
	scheduleCursor   = "schedule"
	schedulerName    = "schedule"
)

// A nil field keeps what the automation says, and an empty value clears it.
type RunOverrides struct {
	Prompt     *string
	Repo       *string
	BaseBranch *string
	Pipeline   *string
	Harness    *string
	Model      *string
	Effort     *string
	Advisor    *string
	RunsOn     *[]string
	Vars       *map[string]string
}

func (o RunOverrides) of(a factory.Automation) factory.Automation {
	replace(&a.Prompt, o.Prompt)
	replace(&a.Repo, trimmed(o.Repo))
	replace(&a.BaseBranch, o.BaseBranch)
	if pipeline := trimmed(o.Pipeline); pipeline != nil && *pipeline != a.Pipeline {
		a.Pipeline, a.Vars = *pipeline, nil
	}
	if name := trimmed(o.Harness); name != nil && *name != a.Harness {
		// The rest named the last harness's model, effort and advisor.
		a.Override = contract.Override{Harness: *name}
	}
	replace(&a.Model, o.Model)
	replace(&a.Effort, o.Effort)
	replace(&a.Advisor, o.Advisor)
	replace(&a.RunsOn, o.RunsOn)
	replace(&a.Vars, o.Vars)
	return a
}

func replace[T any](value, with *T) {
	if with != nil {
		*value = *with
	}
}

func trimmed(value *string) *string {
	if value == nil {
		return nil
	}
	return new(strings.TrimSpace(*value))
}

type Schedule struct {
	Store        *jobstore.Store
	FactoryStore *factory.Store
	MayStart     func(ctx context.Context, userID string) (bool, error)
	Intake       *Intake
	Log          io.Writer
	Interval     time.Duration
	Now          func() time.Time
}

func (s *Schedule) fileAutomations() []factory.Automation {
	return s.Intake.Live.Settings().Automations()
}

func (s *Schedule) HasFileAutomation(name string) bool {
	return hasAutomation(s.fileAutomations(), name)
}

func hasAutomation(list []factory.Automation, name string) bool {
	return slices.ContainsFunc(list, func(a factory.Automation) bool { return a.Name == name })
}

func (s *Schedule) allAutomations(ctx context.Context) ([]factory.Automation, error) {
	files := s.fileAutomations()
	all := slices.Clone(files)
	if s.FactoryStore != nil {
		saved, err := s.FactoryStore.Automations(ctx)
		if err != nil {
			return nil, err
		}
		for _, a := range saved {
			if !hasAutomation(files, a.Name) {
				all = append(all, a)
			}
		}
	}
	slices.SortFunc(all, func(a, b factory.Automation) int { return strings.Compare(a.Name, b.Name) })
	return all, nil
}

func NewSchedule(intake *Intake, mayStart func(context.Context, string) (bool, error), log io.Writer) *Schedule {
	if log == nil {
		log = io.Discard
	}
	return &Schedule{Intake: intake, Store: intake.Store, FactoryStore: intake.FactoryStore, MayStart: mayStart, Log: log, Interval: scheduleInterval, Now: time.Now}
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

func (s *Schedule) Poll(ctx context.Context) error {
	all, err := s.allAutomations(ctx)
	if err != nil {
		return err
	}
	var failures []error
	for _, automation := range all {
		if automation.Schedule == "" {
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

func (s *Schedule) paused(ctx context.Context, automation factory.Automation) (bool, error) {
	if automation.CreatedBy == "" {
		return false, nil
	}
	may, err := s.MayStart(ctx, automation.CreatedBy)
	return !may, err
}

func (s *Schedule) poll(ctx context.Context, automation factory.Automation) error {
	cron, err := automation.Cron()
	if err != nil {
		return err
	}
	base, found, err := s.base(ctx, automation)
	if err != nil {
		return err
	}
	if !found {
		return s.Store.SetCursor(ctx, scheduleCursor, automation.Name, s.Now())
	}
	occurrence := cron.Next(base)
	if occurrence.After(s.Now()) {
		return nil
	}
	_, _, err = s.create(ctx, automation, schedulerName, actsFor(automation), occurrence.UTC().Format(time.RFC3339))
	if access.Permanent(err) {
		// The audit log has it. The automation stays due, so it starts once
		// whoever it acts for has access again.
		return nil
	}
	return err
}

func actsFor(automation factory.Automation) jobs.ActsFor {
	if automation.CreatedBy == "" {
		return jobs.ActsForOperator
	}
	return jobs.ActsForUser(automation.CreatedBy)
}

func (s *Schedule) create(ctx context.Context, automation factory.Automation, by string, actsFor jobs.ActsFor, occurrence string) (jobstore.Job, bool, error) {
	automation, err := automation.Check()
	if err != nil {
		return jobstore.Job{}, false, invalid("%v", err)
	}
	repo, connected, err := s.Intake.repository(ctx, automation.Repo)
	if err != nil {
		return jobstore.Job{}, false, err
	}
	if !connected {
		return jobstore.Job{}, false, invalid("repository %q is not connected", automation.Repo)
	}
	automation.Repo = repo
	now := s.Intake.Live.Settings()
	if err := now.Factory.CheckAutomation(automation, []string{repo}); err != nil {
		return jobstore.Job{}, false, invalid("%v", err)
	}
	pipeline, _ := now.Pipeline(automation.Pipeline)
	vars, err := pipeline.ResolveVars(automation.Vars)
	if err != nil {
		return jobstore.Job{}, false, invalid("%v", err)
	}
	return s.Intake.Orchestrator.Start(ctx, jobstore.NewJob{
		Source:     source(automation),
		Origin:     jobstore.OriginSchedule,
		Repo:       automation.Repo,
		BaseBranch: automation.BaseBranch,
		Title:      automation.Name,
		Body:       automation.Prompt,
		Agent:      automation.Pipeline,
		Override:   automation.Override,
		RunsOn:     automation.RunsOn,
		Vars:       vars,
		CreatedBy:  by,
		ActsFor:    actsFor,
		SourceKey:  "schedule:" + automation.Name + ":" + occurrence,
		Budget:     automation.Budget,
	})
}

// If the automation's last job is still active, RunNow returns that job.
func (s *Schedule) RunNow(ctx context.Context, name, by string, actsFor jobs.ActsFor, overrides RunOverrides) (jobstore.Job, bool, error) {
	automation, err := s.Automation(ctx, name)
	if err != nil {
		return jobstore.Job{}, false, err
	}
	automation.Schedule, automation.Timezone = "", ""
	return s.create(ctx, overrides.of(automation), by, actsFor, fmt.Sprintf("manual:%d", s.Now().UnixNano()))
}

func (s *Schedule) Automation(ctx context.Context, name string) (factory.Automation, error) {
	all, err := s.allAutomations(ctx)
	if err != nil {
		return factory.Automation{}, err
	}
	for _, automation := range all {
		if automation.Name == name {
			return automation, nil
		}
	}
	return factory.Automation{}, jobstore.ErrNotFound
}

type LastJob struct {
	jobstore.Job
	Outcome string
}

type AutomationStatus struct {
	factory.Automation
	NextDue *time.Time
	Paused  bool
	LastJob *LastJob
}

func (s *Schedule) Status(ctx context.Context) ([]AutomationStatus, error) {
	all, err := s.allAutomations(ctx)
	if err != nil {
		return nil, err
	}
	statuses := make([]AutomationStatus, 0, len(all))
	for _, automation := range all {
		status := AutomationStatus{Automation: automation}
		if automation.Schedule != "" {
			if status.Paused, err = s.paused(ctx, automation); err != nil {
				return nil, err
			}
		}
		// Poll reports a schedule that no longer parses.
		if cron, err := automation.Cron(); err == nil && !status.Paused {
			base, found, err := s.base(ctx, automation)
			if err != nil {
				return nil, err
			}
			if !found {
				base = s.Now()
			}
			status.NextDue = new(cron.Next(base))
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
