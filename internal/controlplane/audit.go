package controlplane

import (
	"io"
	"log/slog"
	"net/http"
	"net/netip"
)

type auditLogger struct {
	logger *slog.Logger
}

func newAuditLogger(w io.Writer) *auditLogger {
	if w == nil {
		w = io.Discard
	}
	return &auditLogger{
		logger: slog.New(slog.NewJSONHandler(w, &slog.HandlerOptions{Level: slog.LevelInfo})),
	}
}

func (s *Server) audit(r *http.Request, action, actorID, actorName, target, outcome string, extra ...slog.Attr) {
	if s == nil || s.auditLog == nil {
		return
	}
	var ip, peer netip.Addr
	if r != nil {
		ip, peer = s.origin(r)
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
	s.auditLog.logger.Info("audit", attrs...)
}
