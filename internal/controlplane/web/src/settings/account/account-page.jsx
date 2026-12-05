import React, { useState } from "react";
import { ErrorBanner } from "@/components/ui/error-banner";
import { Panel, PanelSection } from "@/components/ui/panel";
import { api, SignedOutError } from "../../api.js";
import { SettingsHead } from "../head.jsx";
import { accountLine } from "../people.js";
import { TableSkeleton } from "../table-skeleton.jsx";
import { useConfirm } from "../use-confirm.js";
import { fromRoutes, useResource } from "../use-resource";
import { Profile } from "./profile.jsx";
import { SessionsTable } from "./sessions-table.jsx";

const sessionColumns = [["", "w-36"], ["max-sm:hidden", "w-16"], ["max-xl:hidden", "w-24"], ["max-lg:hidden", "w-24"], ["flex-none justify-end", "h-(--size-element-sm) w-20"]];

// AccountPage is who you are signed in as, and every browser signed in as
// you, each of which you can sign out.
export function AccountPage({ me, onSignedOut }) {
  const { data, error: loadError, refreshing, retrying, retry, reload } = useResource(fromRoutes(["/api/v1/me/sessions"]), onSignedOut, { formatError: message => message });
  const sessions = data ? data[0]?.sessions || [] : null;
  const [actionError, setActionError] = useState("");
  const [busyID, setBusyID] = useState("");
  const confirm = useConfirm();

  async function revoke(session) {
    if (busyID) return;
    setBusyID(session.id);
    setActionError("");
    try {
      await api(`/api/v1/me/sessions/${encodeURIComponent(session.id)}`, { method: "DELETE" });
      if (session.current) {
        onSignedOut?.();
        return;
      }
      await reload();
    } catch (failure) {
      if (failure instanceof SignedOutError) onSignedOut?.();
      else setActionError(failure.message);
    } finally {
      setBusyID("");
      confirm.close();
    }
  }

  return <>
    <SettingsHead title="My Account" sub={accountLine(me)} refreshing={Boolean(sessions && refreshing)} />
    <Profile me={me} />
    {actionError && <ErrorBanner message={actionError} />}
    {loadError && <ErrorBanner message={loadError} onRetry={retry} retrying={retrying} />}
    {(sessions || !loadError) && <Panel title="Sessions">
      {!sessions && <TableSkeleton label="Loading sessions" columns={sessionColumns} />}
      {sessions?.length === 0 && <PanelSection>
        <p className="text-sm text-pretty text-text-secondary">No browser is signed in as you. Each browser you sign in from shows here, so you can sign it out.</p>
      </PanelSection>}
      {sessions?.length > 0 && <SessionsTable sessions={sessions} busyID={busyID} confirm={confirm} onRevoke={revoke} />}
    </Panel>}
  </>;
}
