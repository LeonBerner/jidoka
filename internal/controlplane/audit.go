package controlplane

import (
	"io"
	"log/slog"
	"net/http"
	"net/netip"
)

type auditLogger struct {
	logger  *slog.Logger
	origins *origins
}

func newAuditLog(w io.Writer) *slog.Logger {
	if w == nil {
		w = io.Discard
	}
	return slog.New(slog.NewJSONHandler(w, &slog.HandlerOptions{Level: slog.LevelInfo}))
}

func (s *Server) audit(r *http.Request, action, actorID, actorName, target, outcome string, extra ...slog.Attr) {
	s.auditLog.record(r, action, actorID, actorName, target, outcome, extra...)
}

func (a *auditLogger) record(r *http.Request, action, actorID, actorName, target, outcome string, extra ...slog.Attr) {
	var ip, peer netip.Addr
	if r != nil {
		ip, peer = a.origins.of(r)
	}
	attrs := make([]any, 0, 8+len(extra))
	attrs = append(attrs,
		slog.Bool("audit", true),
		slog.String("action", action),
		slog.String("actor_id", actorID),
		slog.String("actor_name", actorName),
		slog.String("target", target),
		slog.String("outcome", outcome),
		slog.String("ip", addrText(ip)),
		slog.String("peer", addrText(peer)),
	)
	for _, attr := range extra {
		attrs = append(attrs, attr)
	}
	a.logger.Info("audit", attrs...)
}
