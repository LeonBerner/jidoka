import type { ChangeEvent } from "react";
import { LoaderCircle, UserCheck, UserX } from "lucide-react";
import { Avatar } from "@/components/ui/avatar";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Select } from "@/components/ui/select";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow, TableRowHead } from "@/components/ui/table";
import { relativeTime } from "../../display";
import { ConfirmRow } from "../confirm-row";
import type { Timestamp } from "@bufbuild/protobuf/wkt";
import { UserRole, type GetMeResponse } from "../../gen/jidoka/v1/identity_pb";
import type { Member } from "../../gen/jidoka/v1/team_pb";
import { displayRole, memberName, roles, signedInProfile } from "../people";
import { Stamp } from "../stamp";
import type { Confirm } from "../use-confirm";
import type { Team } from "./use-team";

const columns = 5;
const soleAdminHint = "At least one active admin is required";

function roleChange(member: Member, role: UserRole): string {
  const word = displayRole(role).toLowerCase();
  const article = /^[aeiou]/.test(word) ? "an" : "a";
  const becomes = `${memberName(member)} becomes ${article} ${word}`;
  return role === UserRole.ADMIN ? becomes : `${becomes} and loses each token they own that ${article} ${word} could not have`;
}

function LastSeen({ value }: { value: Timestamp | undefined }) {
  if (!value) return <span className="text-text-tertiary">Never</span>;
  return <Stamp at={value}>{relativeTime(value)}</Stamp>;
}

function MemberRow({ member, you, soleAdmin, team, confirm }: { member: Member; you: boolean; soleAdmin: boolean; team: Team; confirm: Confirm }) {
  const { busy } = team;
  const { asking } = confirm;
  const disabled = Boolean(member.disabledAt);
  const locked = Boolean(busy || asking);
  const mine = busy?.id === member.id ? busy.kind : "";
  const roleKey = `role:${member.id}`;
  const disableKey = `disable:${member.id}`;
  const pendingRole = asking?.key === roleKey ? asking.role : null;
  const login = member.githubLogin || member.id;

  async function answer(request: () => Promise<boolean>) {
    if (await request()) confirm.close();
  }

  return <>
    <TableRow data-member={login}>
      <TableRowHead className="py-2 font-normal">
        <div className="flex min-w-0 items-center gap-3">
          <Avatar src={member.avatarUrl} name={memberName(member)} className="max-sm:hidden" />
          <div className="flex min-w-0 flex-col">
            <span className="flex min-w-0 flex-wrap items-center gap-2">
              <span className="truncate font-medium text-text-primary">{memberName(member)}</span>
              {you && <Badge>You</Badge>}
              {disabled && <Badge>Disabled</Badge>}
            </span>
            <span className="truncate text-xs text-text-secondary">@{login}</span>
          </div>
        </div>
      </TableRowHead>
      <TableCell className="text-text-secondary max-xl:hidden">{member.email}</TableCell>
      <TableCell>
        <Select
            ref={confirm.trigger(roleKey)}
            aria-label={`Role for ${login}`}
            aria-busy={mine === "role" || undefined}
            className="w-28"
            value={String(pendingRole ?? member.role)}
            disabled={locked || soleAdmin}
            title={soleAdmin ? soleAdminHint : undefined}
            onChange={(event: ChangeEvent<HTMLSelectElement>) => { const next = Number(event.target.value) as UserRole; if (next !== member.role) confirm.ask(roleKey, { role: next }); }}
          >
            {roles.map(([name, label]) => <option key={name} value={String(name)}>{label}</option>)}
        </Select>
      </TableCell>
      <TableCell className="whitespace-nowrap text-text-secondary max-lg:hidden"><LastSeen value={member.lastSeenAt} /></TableCell>
      <TableCell className="text-right">
        {disabled
          ? <Button variant="ghost" size="sm" disabled={locked} aria-busy={mine === "enable" || undefined} aria-label={`Re-enable ${login}`} onClick={() => team.updateMember(member.id, { disabled: false }, "enable")}>
            {mine === "enable" ? <LoaderCircle className="motion-safe:animate-spin-running" aria-hidden="true" /> : <UserCheck aria-hidden="true" />}
            <span className="max-sm:sr-only">{mine === "enable" ? "Re-enabling" : "Re-enable"}</span>
          </Button>
          : <Button ref={confirm.trigger(disableKey)} variant="ghost" size="sm" disabled={locked || soleAdmin} title={soleAdmin ? soleAdminHint : undefined} aria-label={`Disable ${login}`} onClick={() => confirm.ask(disableKey)}>
            <UserX aria-hidden="true" /><span className="max-sm:sr-only">Disable</span>
          </Button>}
      </TableCell>
    </TableRow>
    {pendingRole && <ConfirmRow
      columns={columns}
      label={`Change the role for ${login}?`}
      message={roleChange(member, pendingRole)}
      confirmLabel="Change role"
      busyLabel="Changing role"
      destructive={false}
      busy={mine === "role"}
      onConfirm={() => answer(() => team.updateMember(member.id, { role: pendingRole }, "role"))}
      onCancel={confirm.keep}
    />}
    {asking?.key === disableKey && <ConfirmRow
      columns={columns}
      label={`Disable ${login}?`}
      message={`${memberName(member)} can no longer sign in, and the tokens they own stop working`}
      confirmLabel="Disable member"
      busyLabel="Disabling"
      busy={mine === "disable"}
      onConfirm={() => answer(() => team.updateMember(member.id, { disabled: true }, "disable"))}
      onCancel={confirm.keep}
    />}
  </>;
}

// MembersTable lists everyone on the team: who they are, their role, when
// they were last seen, and turning their access off and on. The last active
// admin can be neither demoted nor disabled.
export function MembersTable({ members, me, team, confirm }: { members: Member[]; me?: GetMeResponse; team: Team; confirm: Confirm }) {
  const signedIn = signedInProfile(me);
  const activeAdmins = members.filter(member => member.role === UserRole.ADMIN && !member.disabledAt).length;
  return <Table label="Members" flush>
    <TableHeader className="static">
      <TableRow>
        <TableHead>Member</TableHead>
        <TableHead className="max-xl:hidden">Email</TableHead>
        <TableHead>Role</TableHead>
        <TableHead className="max-lg:hidden">Last seen</TableHead>
        <TableHead className="text-right"><span className="sr-only">Actions</span></TableHead>
      </TableRow>
    </TableHeader>
    <TableBody>
      {members.map(member => <MemberRow
        key={member.id}
        member={member}
        you={Boolean(signedIn?.id) && signedIn?.id === member.id}
        soleAdmin={member.role === UserRole.ADMIN && !member.disabledAt && activeAdmins <= 1}
        team={team}
        confirm={confirm}
      />)}
    </TableBody>
  </Table>;
}
