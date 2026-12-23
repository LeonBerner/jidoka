package controlplane

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/forge"
)

type forgeAPI struct{ server *Server }

func (a forgeAPI) CreateReadToken(ctx context.Context, request *connect.Request[jidokav1.CreateReadTokenRequest]) (*connect.Response[jidokav1.CreateReadTokenResponse], error) {
	s := a.server
	asked, err := forge.ParseRepo(request.Msg.Repository)
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	named := func(repo string) bool { return strings.EqualFold(repo, asked.String()) }
	caller, _ := principalFromContext(ctx)
	if !slices.ContainsFunc(caller.ForgeRead, named) {
		s.audit(callRequest(ctx, request), "forge.token.created", caller.TokenID, caller.Name, asked.String(), "denied", slog.String("access", "read"))
		return nil, connect.NewError(connect.CodePermissionDenied, fmt.Errorf("token %q cannot read %s; make one that can with jidoka token create --forge-read", caller.Name, asked))
	}
	connected, err := s.intake.Connected(ctx)
	if err != nil {
		return nil, apiError(err)
	}
	index := slices.IndexFunc(connected, named)
	if index < 0 {
		return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("%s is not a project in Jidoka", asked))
	}
	host, repo, err := s.state().forges.Resolve(connected[index])
	if err != nil {
		return nil, apiError(err)
	}
	// The forge starts the lifetime after this moment, so the answer is never too late.
	expires := time.Now().Add(host.Endpoint().TokenLifetime)
	secret, err := host.StepToken(ctx, repo, forge.ScopeRead)
	if errors.Is(err, forge.ErrNoStepToken) {
		return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("a token that only reads %s needs a GitHub App, in github.app of config.yaml", repo))
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeUnavailable, err)
	}
	s.auditAPI(ctx, request, "forge.token.created", repo.String(), slog.String("access", "read"))
	return connect.NewResponse(&jidokav1.CreateReadTokenResponse{Secret: secret, ExpiresAt: timestamp(expires)}), nil
}
