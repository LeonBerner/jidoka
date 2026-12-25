package controlplane

import (
	"context"
	"log/slog"

	"connectrpc.com/connect"

	"github.com/LeonBerner/jidoka/internal/apicall"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/access"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

func apiError(err error) error { return apicall.Error(err) }

func (s *Server) auditAPI(ctx context.Context, request connect.AnyRequest, action, target string, extra ...slog.Attr) {
	s.auditLog.Succeeded(ctx, request, action, target, extra...)
}

func (s *Server) actsFor(ctx context.Context) (jobs.ActsFor, error) { return s.callers.ActsFor(ctx) }

func (s *Server) readable(ctx context.Context, repos []string) (jobs.Repos, error) {
	return s.callers.Readable(ctx, repos)
}

func (s *Server) readableJob(ctx context.Context, id string) (jobstore.Job, error) {
	return s.callers.ReadableJob(ctx, id)
}

func (s *Server) checkExisting(ctx context.Context, request access.Request) error {
	return s.callers.CheckExisting(ctx, request)
}
