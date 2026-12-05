import React from "react";
import { EmptyState } from "@/components/ui/empty-state";
import { ErrorBanner } from "@/components/ui/error-banner";
import { Panel, PanelSection } from "@/components/ui/panel";
import { Code } from "@/components/ui/code";
import { SettingsHead } from "../head.jsx";
import { teamLine } from "../people.js";
import { TableSkeleton } from "../table-skeleton.jsx";
import { useConfirm } from "../use-confirm.js";
import { InviteForm } from "./invite-form.jsx";
import { InviteLink } from "./invite-link.jsx";
import { InvitesTable } from "./invites-table.jsx";
import { MembersTable } from "./members-table.jsx";
import { useTeam } from "./use-team.js";

const memberColumns = [["", "h-6 w-40"], ["max-md:hidden", "w-32"], ["", "h-(--size-element-md) w-28"], ["max-sm:hidden", "w-16"], ["flex-none justify-end", "h-(--size-element-sm) w-20"]];
const inviteColumns = [["", "w-32"], ["max-sm:hidden", "h-5 w-16"], ["max-md:hidden", "w-24"], ["flex-none justify-end", "h-(--size-element-sm) w-40"]];

function Members({ team, me, confirm }) {
  if (!team.members) return <Panel title="Members"><TableSkeleton label="Loading members" columns={memberColumns} rows={3} /></Panel>;
  if (!team.members.length) {
    return <EmptyState title="No members yet">
      <p>People join the team by accepting an invite. Invite a teammate above, or name the first admin with <Code>auth.bootstrap_admin</Code> in <Code>config.yaml</Code>.</p>
    </EmptyState>;
  }
  return <Panel title="Members"><MembersTable members={team.members} me={me} team={team} confirm={confirm} /></Panel>;
}

function Invites({ team, confirm }) {
  return <Panel title="Pending invites">
    {!team.invites && <TableSkeleton label="Loading invites" columns={inviteColumns} />}
    {team.invites?.length === 0 && <PanelSection>
      <p className="text-sm text-pretty text-text-secondary">No invites are waiting. An invite shows here until someone accepts it or it expires.</p>
    </PanelSection>}
    {team.invites?.length > 0 && <InvitesTable invites={team.invites} team={team} confirm={confirm} />}
  </Panel>;
}

// TeamPage invites teammates, sets their roles, and turns their access off
// and on without a redeploy. Changing a role, disabling a member and revoking
// an invite each ask first, in place.
export function TeamPage({ me, onSignedOut }) {
  const team = useTeam(onSignedOut);
  const confirm = useConfirm();
  const loaded = Boolean(team.members);
  const loading = !loaded && !team.loadError;

  return <>
    <SettingsHead
      title="Team"
      sub={loaded && teamLine(team.members, team.invites)}
      loading={loading}
      refreshing={team.refreshing}
    />
    {team.actionError && <ErrorBanner message={team.actionError} />}
    <Panel title="Invite a teammate">
      <PanelSection>
        <InviteForm busy={team.busy || confirm.asking} creating={team.busy?.kind === "create"} onCreate={team.createInvite} />
      </PanelSection>
      {team.inviteLink && <InviteLink link={team.inviteLink} />}
    </Panel>
    {team.loadError && <ErrorBanner message={team.loadError} onRetry={team.retry} retrying={team.retrying} />}
    {(loaded || loading) && <>
      <Members team={team} me={me} confirm={confirm} />
      <Invites team={team} confirm={confirm} />
    </>}
  </>;
}
