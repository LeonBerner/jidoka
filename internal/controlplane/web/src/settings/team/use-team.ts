import { useState } from "react";
import { useQuery } from "@connectrpc/connect-query";
import type { UserRole } from "../../gen/jidoka/v1/identity_pb";
import { TeamService, type Invite } from "../../gen/jidoka/v1/team_pb";
import { errorText, useRetry, useRevalidating, useWrite } from "../../query";

// A Busy is the change in flight: which row it is on, and what it is.
type Busy = { id: string; kind: string };

// A NewInvite is who an invite is for, by GitHub login or by email, and the role
// they get when they accept it.
export type NewInvite = { role: UserRole; githubLogin?: string; email?: string };

// InviteLink is the one-time link an invite made, and who it is for.
export type InviteLink = { url: string; invite?: Invite };

// useTeam loads the members, the forges an admin may link their accounts on,
// and the pending invites, and runs one change to them at a time. busy names
// the change in flight, so only its own control shows the spinner while every
// other control waits. A change asks for both lists again before it is done.
// inviteLink is the one-time link the last invite made: the server never
// shows it again.
export function useTeam() {
  const members = useQuery(TeamService.method.listMembers, {});
  const invites = useQuery(TeamService.method.listInvites, {}, { select: reply => reply.invites });
  const { retry, retrying } = useRetry(async () => { await Promise.all([members.refetch(), invites.refetch()]); });
  const refreshing = useRevalidating(members.isFetching || invites.isFetching);
  const updateMember = useWrite(TeamService.method.updateMember);
  const createInvite = useWrite(TeamService.method.createInvite);
  const regenerateInvite = useWrite(TeamService.method.regenerateInvite);
  const revokeInvite = useWrite(TeamService.method.revokeInvite);
  const linkAccount = useWrite(TeamService.method.linkForgeAccount);
  const unlinkAccount = useWrite(TeamService.method.unlinkForgeAccount);
  const [busy, setBusy] = useState<Busy | null>(null);
  const [actionError, setActionError] = useState("");
  const [inviteLink, setInviteLink] = useState<InviteLink | null>(null);
  // The page shows the people once both lists have arrived.
  const loaded = members.data !== undefined && invites.data !== undefined;

  // run makes one change. Why it failed goes above the page, or to fail when
  // the change has a place of its own to say so.
  async function run(id: string, kind: string, request: () => Promise<unknown>, fail: (reason: string) => void = setActionError): Promise<boolean> {
    if (busy) return false;
    setBusy({ id, kind });
    setActionError("");
    try {
      await request();
      return true;
    } catch (failure) {
      fail(errorText(failure));
      return false;
    } finally {
      setBusy(null);
    }
  }

  return {
    members: loaded ? members.data?.members : null,
    linkableHosts: members.data?.linkableHosts ?? [],
    invites: loaded ? invites.data : null,
    loadError: errorText(members.error) || errorText(invites.error),
    refreshing: loaded && refreshing,
    retrying,
    retry,
    busy,
    actionError,
    inviteLink,
    updateMember: (id: string, patch: { role?: UserRole; disabled?: boolean }, kind: string) => run(id, kind, () => updateMember.mutateAsync({ id, ...patch })),
    createInvite: (invite: NewInvite) => run("new", "create", async () => {
      const created = await createInvite.mutateAsync(invite);
      setInviteLink({ url: created.inviteUrl, invite: created.invite });
    }),
    regenerateInvite: (id: string) => run(id, "regenerate", async () => {
      const regenerated = await regenerateInvite.mutateAsync({ id });
      setInviteLink({ url: regenerated.inviteUrl, invite: regenerated.invite });
    }),
    revokeInvite: (id: string) => run(id, "revoke", () => revokeInvite.mutateAsync({ id })),
    linkAccount: (memberId: string, host: string, login: string, fail: (reason: string) => void) =>
      run(memberId, `link:${host}`, () => linkAccount.mutateAsync({ memberId, host, login }), fail),
    unlinkAccount: (memberId: string, host: string) => run(memberId, `unlink:${host}`, () => unlinkAccount.mutateAsync({ memberId, host })),
  };
}

// Team is what the team page and its tables hold: the people, and the changes
// to make to them.
export type Team = ReturnType<typeof useTeam>;
