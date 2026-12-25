package controlplane

import (
	"context"
	"encoding/json"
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
	"github.com/LeonBerner/jidoka/internal/apicall"
	"github.com/LeonBerner/jidoka/internal/engine"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/identity"
)

func (s *Server) mountAPI(mux *http.ServeMux, role Role) {
	mount := func(path string, handler http.Handler) {
		mux.Handle("/api"+path, http.StripPrefix("/api", s.requireAccess(role, handler)))
	}
	hide := connect.WithHandlerOptions(s.hideInternalErrors(), callCodes())
	limit := connect.WithHandlerOptions(connect.WithReadMaxBytes(maxRequestBytes), hide)
	mount(jidokav1connect.NewRunnerServiceHandler(runnerAPI{current: s.current, callers: s.callers, fleet: s.fleet, store: s.store, runs: s.runs, engine: s.engine, now: s.now, log: s.log}, limit))
	mount(jidokav1connect.NewJobServiceHandler(s.jobAPI(), limit))
	mount(jidokav1connect.NewRunServiceHandler(runAPI{callers: s.callers, runs: s.runs}, limit))
	mount(jidokav1connect.NewAutomationServiceHandler(automationAPI{current: s.current, callers: s.callers, views: s.jobViews(), runs: s.runs, identity: s.identity, access: s.access, factoryStore: s.factoryStore, schedule: s.schedule, intake: s.intake, auditLog: s.auditLog}, limit))
	mount(jidokav1connect.NewPipelineServiceHandler(pipelineAPI{role: role, current: s.current, engine: s.engine, projects: s.projects, reload: s.Reload, log: s.log}, limit))
	mount(jidokav1connect.NewAgentServiceHandler(agentAPI{current: s.current}, limit))
	mount(jidokav1connect.NewIdentityServiceHandler(identityAPI{current: s.current, identity: s.identity, auditLog: s.auditLog, auth: s.auth, version: s.version}, limit))
	mount(jidokav1connect.NewTeamServiceHandler(teamAPI{current: s.current, identity: s.identity, auditLog: s.auditLog, github: s.oauthHTTPClient, githubAPI: s.githubAPIBase}, limit))
	mount(jidokav1connect.NewTokenServiceHandler(tokenAPI{identity: s.identity, auditLog: s.auditLog, auth: s.auth}, limit))
	mount(jidokav1connect.NewSetupServiceHandler(setupAPI{connectedProjects: s.projects, reloadMu: &s.reloadMu, callers: s.callers, fleet: s.fleet, intake: s.intake, now: s.now}, limit))
	mount(jidokav1connect.NewForgeServiceHandler(forgeAPI{reads: s.forgeReads(), auditLog: s.auditLog}, limit))
	mount(jidokav1connect.NewInsightsServiceHandler(insightsAPI{callers: s.callers, insights: s.insights}, limit))
	mount(jidokav1connect.NewEvalServiceHandler(evalAPI{role: role, current: s.current, callers: s.callers, runs: s.runs, insights: s.insights, engine: s.engine, intake: s.intake, auditLog: s.auditLog}, connect.WithReadMaxBytes(maxEvalRequestBytes), hide))
}

func (s *Server) jobViews() jobViews {
	return jobViews{current: s.current, callers: s.callers, store: s.store, runs: s.runs, insights: s.insights, identity: s.identity, engine: s.engine}
}

func (s *Server) jobAPI() jobAPI {
	access := engine.JobAccess{Jobs: s.store, Access: s.access}
	forges := func() forge.Forges { return s.current.Settings().Forges }
	loaded := func() *factory.Factory { return s.current.Settings().Factory }
	return jobAPI{
		jobViews:     s.jobViews(),
		actions:      engine.PersonActions{Access: access, Jobs: s.store, Factory: loaded, Signals: s.orchestrator},
		merge:        engine.PersonMerge{Access: access, Jobs: s.store, Runs: s.runs, People: s.access, Forges: forges, Signals: s.orchestrator, Log: s.log},
		intake:       s.intake,
		orchestrator: s.orchestrator,
		feed:         s.feed,
		auditLog:     s.auditLog,
	}
}

func (s *Server) forgeReads() forgeReads {
	return forgeReads{current: s.current, intake: s.intake, identity: s.identity, access: s.access, auditLog: s.auditLog}
}

// A method with no access is refused, so a forgotten option can only close a
// method, never open one.
func (s *Server) requireAccess(role Role, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r = r.WithContext(apicall.WithTLS(r.Context(), r.TLS != nil))
		method, ok := contractMethod(r.URL.Path)
		if !ok || !role.serves(method) {
			http.NotFound(w, r)
			return
		}
		if method.IsStreamingServer() {
			outliveTimeouts(s.sendTimeout, s.authorized(method, s.counted(streamWatch, next))).ServeHTTP(w, r)
			return
		}
		s.timed(procedure(method), s.authorized(method, next)).ServeHTTP(w, r)
	})
}

func (s *Server) authorized(method protoreflect.MethodDescriptor, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		needed := methodAccess(method)
		if needed == jidokav1.Access_ACCESS_PUBLIC {
			next.ServeHTTP(w, r)
			return
		}
		scope, ok := accessScope(needed)
		if !ok && needed != jidokav1.Access_ACCESS_FORGE {
			refusedWith(r.Context(), http.StatusInternalServerError)
			writeConnectError(w, http.StatusInternalServerError, s.internal(r.URL.Path, fmt.Errorf("%s has no access in the API contract", r.URL.Path)))
			return
		}
		check := func() (Principal, int, error) {
			p, status, err := s.auth.authenticateRequest(r)
			switch {
			case err != nil:
			case needed == jidokav1.Access_ACCESS_FORGE:
				status, err = authorizeForge(p)
			default:
				status, err = authorize(p, scope)
			}
			if status >= http.StatusInternalServerError {
				err = s.internal(r.URL.Path, err)
			}
			return p, status, err
		}
		p, status, err := check()
		if err != nil {
			refusedWith(r.Context(), status)
			writeConnectError(w, status, err)
			return
		}
		ctx := apicall.WithRequest(withPrincipal(r.Context(), p), r)
		if method.IsStreamingServer() {
			// A stream outlives the check that opened it, so it checks again before each
			// message.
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

type recheckKey struct{}

func recheck(ctx context.Context) error {
	if again, ok := ctx.Value(recheckKey{}).(func() error); ok {
		return again()
	}
	return nil
}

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

func methodAccess(m protoreflect.MethodDescriptor) jidokav1.Access {
	options, _ := m.Options().(*descriptorpb.MethodOptions)
	if options == nil {
		return jidokav1.Access_ACCESS_UNSPECIFIED
	}
	return proto.GetExtension(options, jidokav1.E_Access).(jidokav1.Access)
}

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

func writeConnectError(w http.ResponseWriter, status int, err error) {
	code := connectCode(status)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"code": code.String(), "message": err.Error()})
}
