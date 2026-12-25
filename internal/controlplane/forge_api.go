package controlplane

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/apicall"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/identity"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/access"
	"github.com/LeonBerner/jidoka/internal/sources"
)

type forgeAPI struct {
	reads    forgeReads
	auditLog *apicall.AuditLog
}

func (a forgeAPI) CreateReadToken(ctx context.Context, request *connect.Request[jidokav1.CreateReadTokenRequest]) (*connect.Response[jidokav1.CreateReadTokenResponse], error) {
	asked, err := forge.ParseRepo(request.Msg.Repository)
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	caller, _ := principalFromContext(ctx)
	host, repo, err := a.reads.forgeRead(ctx, apicall.HTTPRequest(ctx, request), caller, asked, "forge.token.created")
	if err != nil {
		return nil, err
	}
	// The forge starts the lifetime after this moment, so the answer is never too late.
	expires := time.Now().Add(host.Endpoint().TokenLifetime)
	secret, err := host.StepToken(ctx, repo, forge.ScopeRead)
	if errors.Is(err, forge.ErrNoStepToken) {
		return nil, connect.NewError(connect.CodeFailedPrecondition, noReadToken(repo))
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeUnavailable, err)
	}
	a.auditLog.Succeeded(ctx, request, "forge.token.created", repo.String(), slog.String("access", "read"))
	return connect.NewResponse(&jidokav1.CreateReadTokenResponse{Secret: secret, ExpiresAt: timestamp(expires)}), nil
}

func noReadToken(repo forge.RepoRef) error {
	if repo.Host == forge.GitHubHost {
		return fmt.Errorf("a token that only reads %s needs a GitHub App, in github.app of config.yaml", repo)
	}
	return fmt.Errorf("%s has no token that only reads; read %s through the control plane, at %s%s", repo.Host, repo.Path(), forgeReadRoute, repo)
}

type forgeReads struct {
	current  *current
	intake   *sources.Intake
	identity *identity.Store
	access   *access.Checker
	auditLog *apicall.AuditLog
}

// forgeRead decides whether a forge access token may read a repository now. The
// token must name it, it must be a project, and the owner of the token must be
// able to read it on the forge.
func (f forgeReads) forgeRead(ctx context.Context, r *http.Request, caller Principal, asked forge.RepoRef, action string) (forge.Forge, forge.RepoRef, error) {
	refuse := func(code connect.Code, err error) (forge.Forge, forge.RepoRef, error) {
		f.auditLog.Record(r, action, caller.TokenID, caller.Name, asked.String(), "denied", slog.String("access", "read"), slog.String("reason", err.Error()))
		return nil, forge.RepoRef{}, connect.NewError(code, err)
	}
	named := func(repo string) bool { return strings.EqualFold(repo, asked.String()) }
	if !slices.ContainsFunc(caller.ForgeRead, named) {
		return refuse(connect.CodePermissionDenied, fmt.Errorf("token %q cannot read %s; make one that can with jidoka token create --forge-read", caller.Name, asked))
	}
	connected, err := f.intake.Connected(ctx)
	if err != nil {
		return nil, forge.RepoRef{}, apicall.Error(err)
	}
	index := slices.IndexFunc(connected, named)
	if index < 0 {
		return refuse(connect.CodeFailedPrecondition, fmt.Errorf("%s is not a project in Jidoka", asked))
	}
	owner, err := f.identity.ActsFor(ctx, identity.Maker{TokenID: caller.TokenID})
	if err != nil {
		return nil, forge.RepoRef{}, apicall.Error(err)
	}
	err = f.access.CheckReadsAll(ctx, jobs.ActsForUser(owner), access.Request{Repo: connected[index], Reads: true, Action: "give out access"})
	if err != nil {
		return refuse(connect.CodeOf(apicall.Error(err)), err)
	}
	host, repo, err := f.current.Settings().Forges.Resolve(connected[index])
	if err != nil {
		return nil, forge.RepoRef{}, apicall.Error(err)
	}
	return host, repo, nil
}
