import { Code } from "@/components/ui/code";
import { EmptyState } from "@/components/ui/empty-state";
import { ErrorBanner } from "@/components/ui/error-banner";
import { Panel, PanelSection } from "@/components/ui/panel";
import type { GetMeResponse } from "../../gen/jidoka/v1/identity_pb";
import { SettingsHead } from "../head";
import { teamLine } from "../people";
import { TableSkeleton } from "../table-skeleton";
import { useConfirm, type Confirm } from "../use-confirm";
import { InviteForm } from "./invite-form";
import { InviteLink } from "./invite-link";
import { InvitesTable } from "./invites-table";
import { MembersTable } from "./members-table";
import { useTeam, type Team } from "./use-team";

const memberColumns = [["", "h-6 w-40"], ["max-xl:hidden", "w-32"], ["", "h-(--size-element-md) w-28"], ["max-lg:hidden", "w-16"], ["flex-none justify-end", "h-(--size-element-sm) w-20"]];
const inviteColumns = [["", "w-32"], ["max-sm:hidden", "h-5 w-16"], ["max-xl:hidden", "w-24"], ["flex-none justify-end", "h-(--size-element-sm) w-40"]];

function Members({ team, me, confirm }: { team: Team; me?: GetMeResponse; confirm: Confirm }) {
  if (!team.members) return <Panel title="Members"><TableSkeleton label="Loading members" columns={memberColumns} rows={3} /></Panel>;
  if (!team.members.length) {
    return <EmptyState title="No members yet">
      <p>People join the team by accepting an invite. Invite a teammate above, or name the first admin with <Code>auth.bootstrap_admin</Code> in <Code>config.yaml</Code>.</p>
    </EmptyState>;
  }
  return <Panel title="Members"><MembersTable members={team.members} linkable={team.linkableHosts} me={me} team={team} confirm={confirm} /></Panel>;
}

function Invites({ team, confirm }: { team: Team; confirm: Confirm }) {
  return <Panel title="Pending invites">
    {!team.invites && <TableSkeleton label="Loading invites" columns={inviteColumns} />}
    {team.invites?.length === 0 && <PanelSection>
      <p className="text-sm text-pretty text-text-secondary">No invites are waiting. An invite shows here until someone accepts it or it expires.</p>
    </PanelSection>}
    {team.invites && team.invites.length > 0 && <InvitesTable invites={team.invites} team={team} confirm={confirm} />}
  </Panel>;
}

// TeamPage invites teammates, sets their roles, links their accounts on each
// forge other than GitHub, and turns their access off and on without a
// redeploy. Changing a role, disabling a member, unlinking an account and
// revoking an invite each ask first, in place.
export function TeamPage({ me }: { me?: GetMeResponse }) {
  const team = useTeam();
  const confirm = useConfirm();
  const loaded = Boolean(team.members);
  const loading = !loaded && !team.loadError;

  return <>
    <SettingsHead
      title="Team"
      sub={loaded && teamLine(team.members ?? [], team.invites ?? [])}
      loading={loading}
      refreshing={team.refreshing}
    />
    {team.actionError && <ErrorBanner message={team.actionError} />}
    <Panel title="Invite a teammate">
      <PanelSection>
        <InviteForm busy={team.busy} creating={team.busy?.kind === "create"} onCreate={team.createInvite} />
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
