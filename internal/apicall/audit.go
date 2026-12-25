package apicall

import (
	"context"
	"io"
	"log/slog"
	"net/http"

	"connectrpc.com/connect"

	"github.com/LeonBerner/jidoka/internal/jobs/access"
)

type AuditLog struct {
	logger *slog.Logger
	from   func(r *http.Request) (client, peer string)
}

func NewAuditLog(w io.Writer, from func(r *http.Request) (client, peer string)) *AuditLog {
	if w == nil {
		w = io.Discard
	}
	return &AuditLog{logger: slog.New(slog.NewJSONHandler(w, &slog.HandlerOptions{Level: slog.LevelInfo})), from: from}
}

func (a *AuditLog) Record(r *http.Request, action, actorID, actorName, target, outcome string, extra ...slog.Attr) {
	var ip, peer string
	if r != nil {
		ip, peer = a.from(r)
	}
	attrs := make([]any, 0, 8+len(extra))
	attrs = append(attrs,
		slog.Bool("audit", true),
		slog.String("action", action),
		slog.String("actor_id", actorID),
		slog.String("actor_name", actorName),
		slog.String("target", target),
		slog.String("outcome", outcome),
		slog.String("ip", ip),
		slog.String("peer", peer),
	)
	for _, attr := range extra {
		attrs = append(attrs, attr)
	}
	a.logger.Info("audit", attrs...)
}

func (a *AuditLog) Succeeded(ctx context.Context, request connect.AnyRequest, action, target string, extra ...slog.Attr) {
	caller, _ := CallerFrom(ctx)
	a.Record(HTTPRequest(ctx, request), action, caller.ID(), caller.Name, target, "succeeded", append([]slog.Attr{slog.Bool("api", true), slog.String("method", caller.AuthMethod)}, extra...)...)
}

func (a *AuditLog) WriteRefused(ctx context.Context, refusal *access.Refusal) {
	id, name := string(refusal.ActsFor), refusal.Who
	if caller, ok := CallerFrom(ctx); ok {
		id, name = caller.ID(), caller.Name
	}
	r, _ := ctx.Value(requestKey{}).(*http.Request)
	a.Record(r, "forge.write.refused", id, name, refusal.Target, "denied",
		slog.String("attempted", refusal.Action), slog.String("repository", refusal.Repo),
		slog.String("reason", refusal.Reason), slog.Bool("transient", refusal.Transient))
}
