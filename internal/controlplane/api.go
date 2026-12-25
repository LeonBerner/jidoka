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
	"github.com/LeonBerner/jidoka/internal/identity"
)

func (s *Server) mountAPI(mux *http.ServeMux, role Role) {
	mount := func(path string, handler http.Handler) {
		mux.Handle("/api"+path, http.StripPrefix("/api", s.requireAccess(role, handler)))
	}
	hide := connect.WithHandlerOptions(s.hideInternalErrors(), callCodes())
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
	mount(jidokav1connect.NewForgeServiceHandler(forgeAPI{s}, limit))
	mount(jidokav1connect.NewInsightsServiceHandler(insightsAPI{s}, limit))
	mount(jidokav1connect.NewEvalServiceHandler(evalAPI{server: s, role: role}, connect.WithReadMaxBytes(maxEvalRequestBytes), hide))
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
			p, status, err := s.authenticateRequest(r)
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
