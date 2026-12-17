package controlplane

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/api/jidoka/v1/jidokav1connect"
	"github.com/LeonBerner/jidoka/internal/engine"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/fleet"
	"github.com/LeonBerner/jidoka/internal/identity"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/access"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
	"github.com/LeonBerner/jidoka/internal/sources"
)

// mountAPI serves the public API, defined in api/jidoka/v1, under /api/. A
// procedure is at /api/jidoka.v1.<Service>/<Method>. Every service goes through
// requireAccess, so a method the contract gives no access is never served, and
// every request body is capped at maxRequestBytes, except a StartEval's, which
// carries a whole factory. A failure on the control plane's side is answered
// as errInternal and logged (hideInternalErrors).
func (s *Server) mountAPI(mux *http.ServeMux, role Role) {
	mount := func(path string, handler http.Handler) {
		mux.Handle("/api"+path, http.StripPrefix("/api", s.requireAccess(role, handler)))
	}
	hide := s.hideInternalErrors()
	limit := connect.WithHandlerOptions(connect.WithReadMaxBytes(maxRequestBytes), hide)
	mount(jidokav1connect.NewRunnerServiceHandler(runnerAPI{s}, limit))
	mount(jidokav1connect.NewJobServiceHandler(jobAPI{s}, limit))
	mount(jidokav1connect.NewRunServiceHandler(runAPI{s}, limit))
	mount(jidokav1connect.NewAutomationServiceHandler(automationAPI{s}, limit))
	mount(jidokav1connect.NewPipelineServiceHandler(pipelineAPI{server: s, role: role}, limit))
	mount(jidokav1connect.NewAgentServiceHandler(agentAPI{s}, limit))
	mount(jidokav1connect.NewIdentityServiceHandler(identityAPI{s}, limit))
	mount(jidokav1connect.NewTeamServiceHandler(teamAPI{s}, limit))
	mount(jidokav1connect.NewTokenServiceHandler(tokenAPI{s}, limit))
	mount(jidokav1connect.NewSetupServiceHandler(setupAPI{s}, limit))
	mount(jidokav1connect.NewInsightsServiceHandler(insightsAPI{s}, limit))
	mount(jidokav1connect.NewEvalServiceHandler(evalAPI{server: s, role: role}, connect.WithReadMaxBytes(maxEvalRequestBytes), hide))
}

// requireAccess authenticates a call to a Connect procedure as the method's
// (jidoka.v1.access) option says, and puts the caller in the request context. An
// unknown procedure is a 404. A method with no access is refused, so a
// forgotten option can only close a method, never open one.
func (s *Server) requireAccess(role Role, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r = r.WithContext(context.WithValue(r.Context(), viaTLSKey{}, r.TLS != nil))
		method, ok := contractMethod(r.URL.Path)
		if !ok || !role.serves(method) {
			http.NotFound(w, r)
			return
		}
		if method.IsStreamingServer() {
			next = s.outliveTimeouts(next)
		}
		needed := methodAccess(method)
		if needed == jidokav1.Access_ACCESS_PUBLIC {
			next.ServeHTTP(w, r)
			return
		}
		scope, ok := accessScope(needed)
		if !ok {
			writeConnectError(w, http.StatusInternalServerError, s.internal(r.URL.Path, fmt.Errorf("%s has no access in the API contract", r.URL.Path)))
			return
		}
		check := func() (Principal, int, error) {
			p, status, err := s.authenticateRequest(r)
			if err == nil {
				status, err = authorize(p, scope)
			}
			if status >= http.StatusInternalServerError {
				err = s.internal(r.URL.Path, err)
			}
			return p, status, err
		}
		p, status, err := check()
		if err != nil {
			writeConnectError(w, status, err)
			return
		}
		ctx := context.WithValue(withPrincipal(r.Context(), p), requestKey{}, r)
		if method.IsStreamingServer() {
			// A stream outlives the check that opened it, so it checks again
			// before each message: a revoked token, a session that ended or a
			// user disabled since then ends it.
			ctx = context.WithValue(ctx, recheckKey{}, func() error {
				_, status, err := check()
				if err != nil {
					return connect.NewError(connectCode(status), err)
				}
				return nil
			})
		}
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// recheckKey holds how a stream checks again that its caller may still
// watch.
type recheckKey struct{}

// recheck is nil while the caller who opened a stream may still watch it,
// and the error to end it with once they may not.
func recheck(ctx context.Context) error {
	if again, ok := ctx.Value(recheckKey{}).(func() error); ok {
		return again()
	}
	return nil
}

// connectCode is the Connect code for an HTTP status the access check gives.
func connectCode(status int) connect.Code {
	switch status {
	case http.StatusUnauthorized:
		return connect.CodeUnauthenticated
	case http.StatusForbidden:
		return connect.CodePermissionDenied
	default:
		return connect.CodeInternal
	}
}

// contractMethod is the method of the contract a path such as
// /jidoka.v1.RunnerService/ListRunners names. It is false for a path that names
// no method.
func contractMethod(path string) (protoreflect.MethodDescriptor, bool) {
	service, method, ok := strings.Cut(strings.TrimPrefix(path, "/"), "/")
	if !ok || strings.Contains(method, "/") {
		return nil, false
	}
	descriptor, err := protoregistry.GlobalFiles.FindDescriptorByName(protoreflect.FullName(service + "." + method))
	if err != nil {
		return nil, false
	}
	m, ok := descriptor.(protoreflect.MethodDescriptor)
	return m, ok
}

// methodAccess reads the (jidoka.v1.access) option of a method. A method that
// has none is ACCESS_UNSPECIFIED.
func methodAccess(m protoreflect.MethodDescriptor) jidokav1.Access {
	options, _ := m.Options().(*descriptorpb.MethodOptions)
	if options == nil {
		return jidokav1.Access_ACCESS_UNSPECIFIED
	}
	return proto.GetExtension(options, jidokav1.E_Access).(jidokav1.Access)
}

// methodForgePermission reads the (jidoka.v1.forge_permission) option of a
// method. A method that has none is FORGE_PERMISSION_UNSPECIFIED. The handler of
// one that needs write access checks it, since only the handler knows which
// repository it is for (access.go).
func methodForgePermission(m protoreflect.MethodDescriptor) jidokav1.ForgePermission {
	options, _ := m.Options().(*descriptorpb.MethodOptions)
	if options == nil {
		return jidokav1.ForgePermission_FORGE_PERMISSION_UNSPECIFIED
	}
	return proto.GetExtension(options, jidokav1.E_ForgePermission).(jidokav1.ForgePermission)
}

// accessScope is the token scope an access level needs. It is false for
// ACCESS_PUBLIC, which needs none, and for ACCESS_UNSPECIFIED.
func accessScope(access jidokav1.Access) (string, bool) {
	switch access {
	case jidokav1.Access_ACCESS_READ:
		return identity.ScopeRead, true
	case jidokav1.Access_ACCESS_RUN:
		return identity.ScopeRun, true
	case jidokav1.Access_ACCESS_ADMIN:
		return identity.ScopeAll, true
	}
	return "", false
}

// writeConnectError refuses a Connect unary call the way Connect does, for a
// refusal that comes before any handler history. The Connect code follows from the
// HTTP status.
func writeConnectError(w http.ResponseWriter, status int, err error) {
	code := connectCode(status)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"code": code.String(), "message": err.Error()})
}

// apiError turns an error from the store or the engine into the Connect error
// that tells the caller what to do about it. Anything it does not know is
// internal.
func apiError(err error) error {
	var coded *connect.Error
	switch {
	case errors.As(err, &coded):
		return err
	case access.Permanent(err):
		return connect.NewError(connect.CodePermissionDenied, err)
	case access.Refused(err) != nil, errors.As(err, new(*engine.BranchUnreadError)):
		return connect.NewError(connect.CodeUnavailable, err)
	case errors.Is(err, jobstore.ErrNotFound), errors.Is(err, runstore.ErrNotFound), errors.Is(err, identity.ErrNotFound), errors.Is(err, fleet.ErrNotFound), errors.Is(err, factory.ErrNotFound):
		return connect.NewError(connect.CodeNotFound, err)
	case errors.Is(err, identity.ErrLastAdmin):
		return connect.NewError(connect.CodeFailedPrecondition, err)
	case errors.Is(err, sources.ErrInvalidRequest), errors.Is(err, jobs.ErrNoCheckpoint), errors.Is(err, jobs.ErrNoHeldPush), errors.Is(err, jobstore.ErrInvalidResumeStep):
		return connect.NewError(connect.CodeInvalidArgument, err)
	case errors.Is(err, runstore.ErrNotActive), errors.Is(err, fleet.ErrRunnerBusy), errors.Is(err, fleet.ErrRunnerOnline),
		errors.Is(err, jobs.ErrEnded), errors.Is(err, jobs.ErrStillWorking), errors.Is(err, jobs.ErrIssueTaken), errors.Is(err, jobs.ErrNotWaiting), errors.Is(err, jobs.ErrNotItsPR), errors.Is(err, errGateUnresumable):
		return connect.NewError(connect.CodeFailedPrecondition, err)
	}
	return connect.NewError(connect.CodeInternal, err)
}

// lookupError is apiError for the lookup of the job or run a request names. The
// stores' ErrNotFound does not say what was missing, so a NOT_FOUND error names
// the kind and the ID.
func lookupError(kind, id string, err error) error {
	if errors.Is(err, jobstore.ErrNotFound) || errors.Is(err, runstore.ErrNotFound) {
		return connect.NewError(connect.CodeNotFound, fmt.Errorf("%s %q not found", kind, id))
	}
	return apiError(err)
}

// viaTLSKey holds whether a call arrived over a TLS connection. A Connect
// handler is not given the connection, and the cookies it sets depend on it.
type viaTLSKey struct{}
