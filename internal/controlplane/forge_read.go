package controlplane

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"connectrpc.com/connect"

	"github.com/LeonBerner/jidoka/internal/apicall"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/identity"
)

const (
	// forgeReadRoute serves the reads of a forge that has no token that only
	// reads. Jidoka's own token for that forge never leaves the control plane.
	forgeReadRoute = "/forge/"
	// maxFetchBytes is far more than git sends to say what it has and wants.
	maxFetchBytes = 16 << 20
)

var forgeAnswerHeaders = []string{"Content-Encoding", "Content-Length", "Content-Range", "Content-Type", "ETag", "Last-Modified", "X-Total-Count"}

func (s *Server) readForge(w http.ResponseWriter, r *http.Request) {
	// What a repository holds must not run as a page of Jidoka.
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	caller, status, err := s.forgeReader(r)
	if err != nil {
		if status == http.StatusUnauthorized {
			w.Header().Set("WWW-Authenticate", `Basic realm="Jidoka"`)
		}
		if status >= http.StatusInternalServerError {
			err = s.internal(forgeReadRoute, err)
		}
		http.Error(w, err.Error(), status)
		return
	}
	repo, read, err := parseForgeRead(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	host, repo, err := s.forgeReads().forgeRead(r.Context(), r, caller, repo, "forge.read")
	if err != nil {
		http.Error(w, connectMessage(err), forgeReadStatus(err))
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxFetchBytes))
	if err != nil {
		http.Error(w, "the request is too large or did not arrive whole", http.StatusBadRequest)
		return
	}
	read.Body = strings.NewReader(string(body))
	// A clone can take longer than the server's timeouts.
	controller := http.NewResponseController(w)
	_ = controller.SetReadDeadline(time.Time{})
	_ = controller.SetWriteDeadline(time.Time{})
	answer, err := host.ReadThrough(r.Context(), repo, read)
	switch {
	case errors.Is(err, forge.ErrNotARead):
		s.auditLog.Record(r, "forge.read", caller.TokenID, caller.Name, repo.String(), "denied", slog.String("method", r.Method), slog.String("path", read.Path), slog.String("reason", err.Error()))
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	case errors.Is(err, forge.ErrNoReadThrough):
		http.Error(w, fmt.Sprintf("get a token for %s with jidoka forge token --repo %s", repo, repo), http.StatusNotFound)
		return
	case err != nil:
		http.Error(w, fmt.Sprintf("%s: %v", repo.ForgeName(), err), http.StatusBadGateway)
		return
	}
	defer answer.Body.Close()
	s.auditLog.Record(r, "forge.read", caller.TokenID, caller.Name, repo.String(), "succeeded", slog.String("path", read.Path))
	for _, name := range forgeAnswerHeaders {
		if value := answer.Header.Get(name); value != "" {
			w.Header().Set(name, value)
		}
	}
	w.WriteHeader(answer.StatusCode)
	if _, err := io.Copy(slowWriter{w, controller, s.sendTimeout}, answer.Body); err != nil {
		// The connection must break, or half an answer looks like a whole one.
		panic(http.ErrAbortHandler)
	}
}

// slowWriter sends each part at once, so that git shows progress, and gives up on
// a reader that stops reading.
type slowWriter struct {
	io.Writer
	controller *http.ResponseController
	timeout    time.Duration
}

func (w slowWriter) Write(part []byte) (int, error) {
	_ = w.controller.SetWriteDeadline(time.Now().Add(w.timeout))
	defer func() { _ = w.controller.SetWriteDeadline(time.Time{}) }()
	n, err := w.Writer.Write(part)
	if err != nil {
		return n, err
	}
	return n, w.controller.Flush()
}

// forgeReader takes only a token that the request itself holds, never a cookie,
// so that no page can read through a person's browser. Git sends it as a password.
func (s *Server) forgeReader(r *http.Request) (Principal, int, error) {
	token := bearerToken(r)
	if _, password, ok := r.BasicAuth(); ok {
		token = password
	} else if !hasBearerHeader(r) {
		token = ""
	}
	auth, status, err := s.auth.authenticateToken(r.Context(), token)
	if err != nil {
		return Principal{}, status, err
	}
	caller := Principal{Caller: apicall.Caller{TokenID: auth.ID, Name: auth.Name, AuthMethod: identity.AuthMethodToken}, Kind: "token", TokenRole: auth.Role, ForgeRead: auth.ForgeRead}
	status, err = authorizeForge(caller)
	return caller, status, err
}

// parseForgeRead reads /forge/<host>/<owner>/<name>.git/<git path>, as git asks,
// or /forge/<host>/api/v1/repos/<owner>/<name>/<API path>.
func parseForgeRead(r *http.Request) (forge.RepoRef, forge.Read, error) {
	host, rest, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, forgeReadRoute), "/")
	rest, api := strings.CutPrefix(rest, "api/v1/repos/")
	parts := strings.SplitN(rest, "/", 3)
	if len(parts) < 2 {
		return forge.RepoRef{}, forge.Read{}, errors.New("the address must name a repository, as /forge/<host>/<owner>/<name>.git")
	}
	repo, err := forge.ParseRepo(host + "/" + parts[0] + "/" + parts[1])
	if err != nil {
		return forge.RepoRef{}, forge.Read{}, err
	}
	read := forge.Read{Git: !api, Method: r.Method, Query: r.URL.Query(), Header: r.Header}
	if len(parts) == 3 {
		read.Path = parts[2]
	}
	return repo, read, nil
}

func connectMessage(err error) string {
	var coded *connect.Error
	if errors.As(err, &coded) {
		return coded.Message()
	}
	return err.Error()
}

func forgeReadStatus(err error) int {
	switch connect.CodeOf(err) {
	case connect.CodePermissionDenied:
		return http.StatusForbidden
	case connect.CodeFailedPrecondition:
		return http.StatusNotFound
	case connect.CodeUnavailable:
		return http.StatusServiceUnavailable
	default:
		return http.StatusInternalServerError
	}
}
