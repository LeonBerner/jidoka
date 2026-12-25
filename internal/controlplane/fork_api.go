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
	s, msg := a.server, request.Msg
	caller, _ := apicall.CallerFrom(ctx)
	actsFor, err := s.callers.ActsFor(ctx)
	if err != nil {
		return nil, apicall.Error(err)
	}
	original, err := s.callers.WritableJob(ctx, msg.GetJobId(), actsFor, "fork a job")
	if err != nil {
		return nil, apicall.LookupError("job", msg.GetJobId(), err)
	}
	record, created, err := s.intake.Fork(ctx, sources.ForkRequest{
		Key:      msg.GetKey(),
		Job:      original,
		Prompt:   msg.GetPrompt(),
		Override: overrideOf(msg),
		Origin:   requestOrigin(ctx, request.Header()),
		ActsFor:  actsFor,
	}, caller.Name)
	if err != nil {
		return nil, apicall.Error(err)
	}
	if created {
		s.auditLog.Succeeded(ctx, request, "job.forked", record.ID)
	}
	job, err := s.jobFor(ctx, record)
	if err != nil {
		return nil, apicall.Error(err)
	}
	return connect.NewResponse(&jidokav1.ForkJobResponse{Job: job, Created: created}), nil
}

// A fork is in the repository of the job it was forked from, so whoever may
// read one may read the other.
func (s *Server) comparedJobs(ctx context.Context, record jobstore.Job) ([]*jidokav1.ComparedJob, error) {
	records := []jobstore.Job{record}
	if record.ForkOf != "" {
		original, err := s.store.Job(ctx, record.ForkOf)
		if err != nil && !errors.Is(err, jobstore.ErrNotFound) {
			return nil, err
		}
		if err == nil {
			records = []jobstore.Job{original, record}
		}
	}
	forks, err := s.store.Forks(ctx, record.ID)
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
	changes, err := s.runs.ChangesByJob(ctx, ids)
	if err != nil {
		return nil, err
	}
	compared := make([]*jidokav1.ComparedJob, len(records))
	for index, each := range records {
		job, err := s.jobFor(ctx, each)
		if err != nil {
			return nil, err
		}
		figures, err := s.insights.JobFigures(ctx, each.ID)
		if err != nil {
			return nil, err
		}
		compared[index] = &jidokav1.ComparedJob{Job: job, Figures: figuresMessage(figures)}
		if change, measured := changes[each.ID]; measured {
			compared[index].Change = &jidokav1.ChangeSize{Files: int64(change.Latest.Files), Additions: int64(change.Latest.Additions), Deletions: int64(change.Latest.Deletions)}
		}
	}
	s.readChecks(ctx, records, func(index int, checks *jidokav1.ChecksSummary) { compared[index].Checks = checks })
	return compared, nil
}
