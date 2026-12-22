import { useState } from "react";
import { useQuery } from "@connectrpc/connect-query";
import type { UserRole } from "../../gen/jidoka/v1/identity_pb";
import { TeamService, type Invite } from "../../gen/jidoka/v1/team_pb";
import { errorText, useRetry, useRevalidating, useWrite } from "../../query";

type Busy = { id: string; kind: string };

export type NewInvite = { role: UserRole; githubLogin?: string; email?: string };

export type InviteLink = { url: string; invite?: Invite };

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
  const loaded = members.data !== undefined && invites.data !== undefined;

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
    revokeInvite: (id: string) => run(id, "revoke", async () => {
      await revokeInvite.mutateAsync({ id });
      setInviteLink(current => (current?.invite?.id === id ? null : current));
    }),
    linkAccount: (memberId: string, host: string, login: string, fail: (reason: string) => void) =>
      run(memberId, `link:${host}`, () => linkAccount.mutateAsync({ memberId, host, login }), fail),
    unlinkAccount: (memberId: string, host: string) => run(memberId, `unlink:${host}`, () => unlinkAccount.mutateAsync({ memberId, host })),
  };
}

export type Team = ReturnType<typeof useTeam>;
