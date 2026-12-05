import { useState } from "react";
import { describeError, SignedOutError, team as teamClient } from "../../client";
import type { UserRole } from "../../gen/jidoka/v1/identity_pb";
import type { Invite, Member } from "../../gen/jidoka/v1/team_pb";
import { useResource, type Resource } from "../use-resource";

// The People a page lists: the members, and the invites no one has accepted.
type People = { members: Member[]; invites: Invite[] };

const people: Resource<People> = {
  key: "ListMembers ListInvites",
  load: async () => {
    const [members, invites] = await Promise.all([teamClient.listMembers({}), teamClient.listInvites({})]);
    return { members: members.members, invites: invites.invites };
  },
};

// A Busy is the change in flight: which row it is on, and what it is.
type Busy = { id: string; kind: string };

// A NewInvite is who an invite is for, by GitHub login or by email, and the role
// they get when they accept it.
export type NewInvite = { role: UserRole; githubLogin?: string; email?: string };

// InviteLink is the one-time link an invite made, and who it is for.
export type InviteLink = { url: string; invite?: Invite };

// useTeam loads the members and the pending invites, and runs one change to
// them at a time. busy names the change in flight, so only its own control
// shows the spinner while every other control waits. inviteLink is the
// one-time link the last invite made: the server never shows it again.
export function useTeam(onSignedOut?: () => void) {
  const { data, error: loadError, refreshing, retrying, retry, reload } = useResource(people, onSignedOut, { formatError: message => message });
  const [busy, setBusy] = useState<Busy | null>(null);
  const [actionError, setActionError] = useState("");
  const [inviteLink, setInviteLink] = useState<InviteLink | null>(null);

  async function run(id: string, kind: string, request: () => Promise<unknown>): Promise<boolean> {
    if (busy) return false;
    setBusy({ id, kind });
    setActionError("");
    try {
      await request();
      await reload();
      return true;
    } catch (failure) {
      if (failure instanceof SignedOutError) onSignedOut?.();
      else setActionError(describeError(failure));
      return false;
    } finally {
      setBusy(null);
    }
  }

  return {
    members: data?.members ?? null,
    invites: data?.invites ?? null,
    loadError,
    refreshing: Boolean(data && refreshing),
    retrying,
    retry,
    busy,
    actionError,
    inviteLink,
    updateMember: (id: string, patch: { role?: UserRole; disabled?: boolean }, kind: string) => run(id, kind, () => teamClient.updateMember({ id, ...patch })),
    createInvite: (invite: NewInvite) => run("new", "create", async () => {
      const created = await teamClient.createInvite(invite);
      setInviteLink({ url: created.inviteUrl, invite: created.invite });
    }),
    regenerateInvite: (id: string) => run(id, "regenerate", async () => {
      const regenerated = await teamClient.regenerateInvite({ id });
      setInviteLink({ url: regenerated.inviteUrl, invite: regenerated.invite });
    }),
    revokeInvite: (id: string) => run(id, "revoke", () => teamClient.revokeInvite({ id })),
  };
}

// Team is what the team page and its tables hold: the people, and the changes
// to make to them.
export type Team = ReturnType<typeof useTeam>;
