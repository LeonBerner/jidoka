import { useState } from "react";
import { useQuery } from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { ErrorBanner } from "@/components/ui/error-banner";
import { Panel, PanelSection } from "@/components/ui/panel";
import { IdentityService, type BrowserSession, type GetMeResponse } from "../../gen/jidoka/v1/identity_pb";
import { errorText, keyOf, useEndSession, useRetry, useRevalidating, useWrite } from "../../query";
import { SettingsHead } from "../head";
import { accountLine } from "../people";
import { TableSkeleton } from "../table-skeleton";
import { useConfirm } from "../use-confirm";
import { Profile } from "./profile";
import { SessionsTable } from "./sessions-table";

const sessionColumns = [["", "w-36"], ["max-sm:hidden", "w-16"], ["max-xl:hidden", "w-24"], ["max-lg:hidden", "w-24"], ["flex-none justify-end", "h-(--size-element-sm) w-20"]];

// AccountPage is who you are signed in as, and every browser signed in as
// you, each of which you can sign out.
export function AccountPage({ me }: { me?: GetMeResponse }) {
  const list = useQuery(IdentityService.method.listMySessions, {}, { select: reply => reply.sessions });
  const { retry, retrying } = useRetry(list.refetch);
  const refreshing = useRevalidating(list.isFetching);
  const sessions = list.data;
  const loadError = errorText(list.error);
  // Revoking a session of another browser refreshes the list. Revoking this
  // one ends this browser's session, so there is no list to refresh.
  const revokeSession = useWrite(IdentityService.method.revokeMySession, { invalidates: [] });
  const client = useQueryClient();
  const endSession = useEndSession();
  const [actionError, setActionError] = useState("");
  const [busyID, setBusyID] = useState("");
  const confirm = useConfirm();

  async function revoke(session: BrowserSession) {
    if (busyID) return;
    setBusyID(session.id);
    setActionError("");
    try {
      await revokeSession.mutateAsync({ id: session.id });
      if (session.current) endSession();
      else await client.invalidateQueries({ queryKey: keyOf(IdentityService.method.listMySessions) });
    } catch (failure) {
      setActionError(errorText(failure));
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
