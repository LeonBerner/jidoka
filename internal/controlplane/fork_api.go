package controlplane

import (
	"context"
	"errors"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/apicall"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/sources"
)

func (a jobAPI) ForkJob(ctx context.Context, request *connect.Request[jidokav1.ForkJobRequest]) (*connect.Response[jidokav1.ForkJobResponse], error) {
	msg := request.Msg
	caller, _ := apicall.CallerFrom(ctx)
	actsFor, err := a.callers.ActsFor(ctx)
	if err != nil {
		return nil, apicall.Error(err)
	}
	record, created, err := a.intake.Fork(ctx, sources.ForkRequest{
		Key:          msg.GetKey(),
		JobID:        msg.GetJobId(),
		Prompt:       msg.GetPrompt(),
		AgentOptions: optionsOf(msg.GetOptions()),
		Origin:       requestOrigin(ctx, request.Header()),
		ActsFor:      actsFor,
	}, caller.Name)
	if err != nil {
		return nil, apicall.LookupError("job", msg.GetJobId(), err)
	}
	if created {
		a.auditLog.Succeeded(ctx, request, "job.forked", record.ID)
	}
	job, err := a.jobFor(ctx, record)
	if err != nil {
		return nil, apicall.Error(err)
	}
	return connect.NewResponse(&jidokav1.ForkJobResponse{Job: job, Created: created}), nil
}

// A fork is in the repository of the job it was forked from, so whoever may
// read one may read the other.
func (v jobViews) comparedJobs(ctx context.Context, record jobstore.Job) ([]*jidokav1.ComparedJob, error) {
	records := []jobstore.Job{record}
	if record.ForkOf != "" {
		original, err := v.store.Job(ctx, record.ForkOf)
		if err != nil && !errors.Is(err, jobstore.ErrNotFound) {
			return nil, err
		}
		if err == nil {
			records = []jobstore.Job{original, record}
		}
	}
	forks, err := v.store.Forks(ctx, record.ID)
	if err != nil {
		return nil, err
	}
	records = append(records, forks...)
	if len(records) == 1 {
		return nil, nil
	}
	ids := make([]string, len(records))
	for index, each := range records {
		ids[index] = each.ID
	}
	changes, err := v.store.ChangesByJob(ctx, ids)
	if err != nil {
		return nil, err
	}
	compared := make([]*jidokav1.ComparedJob, len(records))
	for index, each := range records {
		job, err := v.jobFor(ctx, each)
		if err != nil {
			return nil, err
		}
		figures, err := v.insights.JobFigures(ctx, each.ID)
		if err != nil {
			return nil, err
		}
		compared[index] = &jidokav1.ComparedJob{Job: job, Figures: figuresMessage(figures)}
		if change, measured := changes[each.ID]; measured {
			compared[index].Change = &jidokav1.ChangeSize{Files: int64(change.Latest.Files), Additions: int64(change.Latest.Additions), Deletions: int64(change.Latest.Deletions)}
		}
	}
	v.readChecks(ctx, records, func(index int, checks *jidokav1.ChecksSummary) { compared[index].Checks = checks })
	return compared, nil
}
