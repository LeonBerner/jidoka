package controlplane

import (
	"context"
	"errors"
	"log/slog"
	"strings"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/identity"
)

// teamAPI serves jidoka.v1.TeamService.
type teamAPI struct{ server *Server }

// actor is who made a call, as the audit log and the invites name them.
func actor(ctx context.Context) (id, name string) {
	caller, _ := principalFromContext(ctx)
	if caller.UserID != "" {
		return caller.UserID, caller.Name
	}
	return caller.TokenID, caller.Name
}

func (s *Server) inviteURL(secret string) string {
	path := "/#/invite#" + secret
	if pub := strings.TrimRight(s.state().config.Server.PublicURL, "/"); pub != "" {
		return pub + path
	}
	return path
}

func memberMessage(user identity.User) *jidokav1.Member {
	return &jidokav1.Member{
		Id:          user.ID,
		Role:        userRoles.value(user.Role, jidokav1.UserRole_USER_ROLE_UNSPECIFIED),
		GithubLogin: user.GitHubLogin(),
		Email:       user.Email,
		Name:        user.Name,
		AvatarUrl:   user.AvatarURL,
		InvitedBy:   user.InvitedBy,
		DisabledAt:  timestampPointer(user.DisabledAt),
		LastSeenAt:  timestampPointer(user.LastSeenAt),
		CreatedAt:   timestamp(user.CreatedAt),
		UpdatedAt:   timestamp(user.UpdatedAt),
	}
}

func inviteMessage(invite identity.Invite) *jidokav1.Invite {
	return &jidokav1.Invite{
		Id:          invite.ID,
		Role:        userRoles.value(invite.Role, jidokav1.UserRole_USER_ROLE_UNSPECIFIED),
		GithubLogin: invite.GitHubLogin,
		Email:       invite.Email,
		CreatedBy:   invite.CreatedBy,
		ExpiresAt:   timestamp(invite.ExpiresAt),
		CreatedAt:   timestamp(invite.CreatedAt),
	}
}

func (a teamAPI) ListMembers(ctx context.Context, _ *connect.Request[jidokav1.ListMembersRequest]) (*connect.Response[jidokav1.ListMembersResponse], error) {
	users, err := a.server.identity.ListUsers(ctx)
	if err != nil {
		return nil, apiError(err)
	}
	response := &jidokav1.ListMembersResponse{}
	for _, user := range users {
		response.Members = append(response.Members, memberMessage(user))
	}
	reply := connect.NewResponse(response)
	return reply, nil
}

func (a teamAPI) UpdateMember(ctx context.Context, request *connect.Request[jidokav1.UpdateMemberRequest]) (*connect.Response[jidokav1.UpdateMemberResponse], error) {
	msg := request.Msg
	if msg.Role == nil && msg.Disabled == nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("specify role or disabled"))
	}
	var role *string
	if msg.Role != nil {
		name, ok := userRoles.name(*msg.Role)
		if !ok {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("role must be admin, member, or viewer"))
		}
		role = &name
	}
	updated, err := a.server.identity.UpdateUser(ctx, msg.Id, role, msg.Disabled)
	switch {
	case errors.Is(err, identity.ErrNotFound):
		return nil, connect.NewError(connect.CodeNotFound, errors.New("member not found"))
	case err != nil:
		return nil, apiError(err)
	}
	if role != nil {
		a.server.auditAPI(ctx, request, "member.role_changed", updated.ID, slog.String("role", updated.Role))
	}
	if msg.Disabled != nil {
		action := "member.enabled"
		if *msg.Disabled {
			action = "member.disabled"
		}
		a.server.auditAPI(ctx, request, action, updated.ID)
	}
	return connect.NewResponse(&jidokav1.UpdateMemberResponse{Member: memberMessage(updated)}), nil
}

func (a teamAPI) ListInvites(ctx context.Context, _ *connect.Request[jidokav1.ListInvitesRequest]) (*connect.Response[jidokav1.ListInvitesResponse], error) {
	invites, err := a.server.identity.ListPendingInvites(ctx)
	if err != nil {
		return nil, apiError(err)
	}
	response := &jidokav1.ListInvitesResponse{}
	for _, invite := range invites {
		response.Invites = append(response.Invites, inviteMessage(invite))
	}
	reply := connect.NewResponse(response)
	return reply, nil
}

func (a teamAPI) CreateInvite(ctx context.Context, request *connect.Request[jidokav1.CreateInviteRequest]) (*connect.Response[jidokav1.CreateInviteResponse], error) {
	s, msg := a.server, request.Msg
	role, ok := userRoles.name(msg.Role)
	if !ok {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("role must be admin, member, or viewer"))
	}
	createdBy, name := actor(ctx)
	if createdBy == "" {
		createdBy = name
	}
	// An invite is for the account that has the login now, by its ID.
	var account identity.GitHubAccount
	if strings.TrimSpace(msg.GithubLogin) != "" {
		var err error
		account, err = identity.FindGitHubAccount(ctx, s.oauthHTTPClient, s.githubAPIBase, msg.GithubLogin)
		if errors.Is(err, identity.ErrNoGitHubAccount) {
			return nil, connect.NewError(connect.CodeInvalidArgument, err)
		}
		if err != nil {
			return nil, connect.NewError(connect.CodeUnavailable, err)
		}
	}
	invite, secret, err := s.identity.CreateInvite(ctx, role, account, msg.Email, createdBy)
	if errors.Is(err, identity.ErrInviteConflict) {
		return nil, connect.NewError(connect.CodeAlreadyExists, errors.New("a member matching this target already exists; update or re-enable them in Settings → Team"))
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	target := "github:" + invite.GitHubLogin
	if invite.GitHubLogin == "" {
		target = invite.Email
	}
	s.auditAPI(ctx, request, "invite.created", invite.ID, slog.String("role", invite.Role), slog.String("invite_target", target))
	reply := connect.NewResponse(&jidokav1.CreateInviteResponse{Invite: inviteMessage(invite), InviteUrl: s.inviteURL(secret)})
	return reply, nil
}

func (a teamAPI) RegenerateInvite(ctx context.Context, request *connect.Request[jidokav1.RegenerateInviteRequest]) (*connect.Response[jidokav1.RegenerateInviteResponse], error) {
	s := a.server
	invite, secret, err := s.identity.RegenerateInvite(ctx, request.Msg.Id)
	if errors.Is(err, identity.ErrNotFound) {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("invite not found"))
	}
	if err != nil {
		return nil, apiError(err)
	}
	s.auditAPI(ctx, request, "invite.regenerated", invite.ID)
	reply := connect.NewResponse(&jidokav1.RegenerateInviteResponse{Invite: inviteMessage(invite), InviteUrl: s.inviteURL(secret)})
	return reply, nil
}

func (a teamAPI) RevokeInvite(ctx context.Context, request *connect.Request[jidokav1.RevokeInviteRequest]) (*connect.Response[jidokav1.RevokeInviteResponse], error) {
	s := a.server
	id := request.Msg.Id
	if err := s.identity.RevokeInvite(ctx, id); errors.Is(err, identity.ErrNotFound) {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("invite not found"))
	} else if err != nil {
		return nil, apiError(err)
	}
	s.auditAPI(ctx, request, "invite.revoked", id)
	return connect.NewResponse(&jidokav1.RevokeInviteResponse{}), nil
}
