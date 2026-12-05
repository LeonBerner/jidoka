import { useState } from "react";
import { ErrorBanner } from "@/components/ui/error-banner";
import { Panel, PanelSection } from "@/components/ui/panel";
import { describeError, identity, SignedOutError } from "../../client";
import type { BrowserSession, GetMeResponse } from "../../gen/jidoka/v1/identity_pb";
import { SettingsHead } from "../head";
import { accountLine } from "../people";
import { TableSkeleton } from "../table-skeleton";
import { useConfirm } from "../use-confirm";
import { useResource, type Resource } from "../use-resource";
import { Profile } from "./profile";
import { SessionsTable } from "./sessions-table";

const sessionColumns = [["", "w-36"], ["max-sm:hidden", "w-16"], ["max-xl:hidden", "w-24"], ["max-lg:hidden", "w-24"], ["flex-none justify-end", "h-(--size-element-sm) w-20"]];

const mySessions: Resource<BrowserSession[]> = {
  key: "ListMySessions",
  load: async () => (await identity.listMySessions({})).sessions,
};

// AccountPage is who you are signed in as, and every browser signed in as
// you, each of which you can sign out.
export function AccountPage({ me, onSignedOut }: { me?: GetMeResponse; onSignedOut?: () => void }) {
  const { data: sessions, error: loadError, refreshing, retrying, retry, reload } = useResource(mySessions, onSignedOut, { formatError: message => message });
  const [actionError, setActionError] = useState("");
  const [busyID, setBusyID] = useState("");
  const confirm = useConfirm();

  async function revoke(session: BrowserSession) {
    if (busyID) return;
    setBusyID(session.id);
    setActionError("");
    try {
      await identity.revokeMySession({ id: session.id });
      if (session.current) {
        onSignedOut?.();
        return;
      }
      await reload();
    } catch (failure) {
      if (failure instanceof SignedOutError) onSignedOut?.();
      else setActionError(describeError(failure));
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
      {sessions && sessions.length > 0 && <SessionsTable sessions={sessions} busyID={busyID} confirm={confirm} onRevoke={revoke} />}
    </Panel>}
  </>;
}
