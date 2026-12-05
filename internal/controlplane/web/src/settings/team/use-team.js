import { useState } from "react";
import { api, SignedOutError } from "../../api.js";
import { useResource } from "../use-resource.js";

// useTeam loads the members and the pending invites, and runs one change to
// them at a time. busy names the change in flight, so only its own control
// shows the spinner while every other control waits. inviteLink is the
// one-time link the last invite made: the server never shows it again.
export function useTeam(onSignedOut) {
  const { data, error: loadError, refreshing, retrying, retry, reload } = useResource(
    ["/api/v1/team/members", "/api/v1/team/invites"],
    onSignedOut,
    { formatError: message => message },
  );
  const [busy, setBusy] = useState(null);
  const [actionError, setActionError] = useState("");
  const [inviteLink, setInviteLink] = useState(null);

  async function run(id, kind, request) {
    if (busy) return false;
    setBusy({ id, kind });
    setActionError("");
    try {
      await request();
      await reload();
      return true;
    } catch (failure) {
      if (failure instanceof SignedOutError) onSignedOut?.();
      else setActionError(failure.message);
      return false;
    } finally {
      setBusy(null);
    }
  }

  const member = id => `/api/v1/team/members/${encodeURIComponent(id)}`;
  const invite = id => `/api/v1/team/invites/${encodeURIComponent(id)}`;

  return {
    members: data ? data[0]?.members || [] : null,
    invites: data ? data[1]?.invites || [] : null,
    loadError,
    refreshing: Boolean(data && refreshing),
    retrying,
    retry,
    busy,
    actionError,
    inviteLink,
    updateMember: (id, patch, kind) => run(id, kind, () => api(member(id), { method: "PATCH", body: patch })),
    createInvite: body => run("new", "create", async () => {
      setInviteLink(null);
      const created = await api("/api/v1/team/invites", { method: "POST", body });
      setInviteLink({ url: created.invite_url, invite: created.invite });
    }),
    regenerateInvite: id => run(id, "regenerate", async () => {
      setInviteLink(null);
      const regenerated = await api(`${invite(id)}/regenerate`, { method: "POST" });
      setInviteLink({ url: regenerated.invite_url, invite: regenerated.invite });
    }),
    revokeInvite: id => run(id, "revoke", () => api(invite(id), { method: "DELETE" })),
  };
}
