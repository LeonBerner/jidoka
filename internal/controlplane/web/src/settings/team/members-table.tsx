import { useEffect, useRef, useState, type ChangeEvent, type FormEvent, type KeyboardEvent } from "react";
import { Link, LoaderCircle, Unlink, UserCheck, UserX } from "lucide-react";
import { Avatar } from "@/components/ui/avatar";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Field } from "@/components/ui/field";
import { IconButton } from "@/components/ui/icon-button";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow, TableRowHead } from "@/components/ui/table";
import { relativeTime } from "../../display";
import { ConfirmRow } from "../confirm-row";
import type { Timestamp } from "@bufbuild/protobuf/wkt";
import { UserRole, type GetMeResponse } from "../../gen/jidoka/v1/identity_pb";
import type { Member } from "../../gen/jidoka/v1/team_pb";
import { accountLines, displayRole, forgeName, githubHost, memberName, roles, showsAccounts, signedInProfile } from "../people";
import { Stamp } from "../stamp";
import type { Confirm } from "../use-confirm";
import type { Team } from "./use-team";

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

// The keys of the controls that link and unlink a member's account on a
// forge, which a question about them names.
const linkKey = (member: Member, host: string) => `link:${member.id}:${host}`;
const unlinkKey = (member: Member, host: string) => `unlink:${member.id}:${host}`;

// Accounts lists a member's forge accounts, one forge to a line, the forges
// and the logins each in a column of their own. GitHub's comes from signing
// in, so only the others can be unlinked; a forge an admin may link with no
// account on it offers Link where the login would be.
function Accounts({ member, login, linkable, team, confirm }: { member: Member; login: string; linkable: string[]; team: Team; confirm: Confirm }) {
  const locked = Boolean(team.busy || confirm.asking);
  return <ul className="grid grid-cols-[repeat(3,max-content)] items-center gap-x-2 gap-y-1 py-2">
    {accountLines(member.accounts, linkable).map(({ host, login: account }) => <li key={host} data-account={host} className="col-span-3 grid grid-cols-subgrid items-center">
      <span className="text-xs text-text-secondary">{forgeName(host)}</span>
      {account
        ? <span>@{account}</span>
        : <Button ref={confirm.trigger(linkKey(member, host))} variant="ghost" size="sm" className="justify-self-start" aria-label={`Link ${login} on ${host}`} disabled={locked} onClick={() => confirm.ask(linkKey(member, host), { host })}>
          <Link aria-hidden="true" />Link
        </Button>}
      {account && host !== githubHost && <IconButton ref={confirm.trigger(unlinkKey(member, host))} size="sm" label={`Unlink @${account} on ${host}`} disabled={locked} onClick={() => confirm.ask(unlinkKey(member, host), { host })}>
        <Unlink aria-hidden="true" />
      </IconButton>}
    </li>)}
  </ul>;
}

// LinkRow asks in place, under the member's row, for their login on a forge.
// The forge looks the login up, and a refusal shows under it. Escape or
// Cancel takes the focus back to Link.
function LinkRow({ columns, member, login, host, team, confirm }: { columns: number; member: Member; login: string; host: string; team: Team; confirm: Confirm }) {
  const [value, setValue] = useState("");
  const [error, setError] = useState("");
  const input = useRef<HTMLInputElement>(null);
  const linking = team.busy?.id === member.id && team.busy.kind === `link:${host}`;
  useEffect(() => input.current?.focus(), []);

  async function submit(event: FormEvent) {
    event.preventDefault();
    const trimmed = value.trim();
    if (!trimmed || team.busy) return;
    setError("");
    if (await team.linkAccount(member.id, host, trimmed, setError)) confirm.close();
  }
  function keyDown(event: KeyboardEvent) {
    if (event.key !== "Escape" || linking) return;
    event.stopPropagation();
    confirm.keep();
  }

  return <TableRow data-link-row className="bg-background-hover">
    <TableCell colSpan={columns} className="py-2">
      <form aria-label={`Link ${login} on ${host}`} onSubmit={submit} onKeyDown={keyDown} className="flex flex-col gap-2 sm:flex-row sm:items-start sm:justify-end">
        <Field label={`${memberName(member)}’s login on ${host}`} error={error} className="sm:w-64">
          <Input ref={input} value={value} onChange={(event: ChangeEvent<HTMLInputElement>) => { setValue(event.target.value); setError(""); }} autoComplete="off" spellCheck={false} disabled={linking} />
        </Field>
        {/* The buttons line up with the input, under the field's label. */}
        <span className="flex justify-end gap-2 sm:mt-5">
          <Button variant="ghost" size="md" disabled={linking} onClick={confirm.keep}>Cancel</Button>
          <Button type="submit" variant="secondary" size="md" disabled={linking || !value.trim()} aria-busy={linking || undefined}>
            {linking ? <LoaderCircle className="motion-safe:animate-spin-running" aria-hidden="true" /> : <Link aria-hidden="true" />}
            {linking ? "Linking" : "Link account"}
          </Button>
        </span>
      </form>
    </TableCell>
  </TableRow>;
}

function MemberRow({ member, you, soleAdmin, accounts, team, confirm }: { member: Member; you: boolean; soleAdmin: boolean; accounts: string[] | null; team: Team; confirm: Confirm }) {
  const { busy } = team;
  const { asking } = confirm;
  const disabled = Boolean(member.disabledAt);
  const locked = Boolean(busy || asking);
  const mine = busy?.id === member.id ? busy.kind : "";
  const columns = accounts ? 6 : 5;
  const roleKey = `role:${member.id}`;
  const disableKey = `disable:${member.id}`;
  const pendingRole = asking?.key === roleKey ? asking.role : null;
  const login = member.githubLogin || member.id;
  // The forge a question on this row is about: one to link, or one to unlink.
  const host = asking?.host ?? "";
  const linking = Boolean(host) && asking?.key === linkKey(member, host);
  const unlinking = asking?.key === unlinkKey(member, host) ? member.accounts.find(account => account.host === host) : undefined;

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
            {/* A phone has no room for the accounts column, so the other accounts go under the login. */}
            {accounts && <span className="text-xs text-text-secondary sm:hidden">{member.accounts.filter(account => account.host !== githubHost).map(account => `@${account.login} on ${account.host}`).join(", ")}</span>}
          </div>
        </div>
      </TableRowHead>
      <TableCell className="text-text-secondary max-xl:hidden">{member.email}</TableCell>
      {accounts && <TableCell className="max-sm:hidden"><Accounts member={member} login={login} linkable={accounts} team={team} confirm={confirm} /></TableCell>}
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
    {linking && <LinkRow columns={columns} member={member} login={login} host={host} team={team} confirm={confirm} />}
    {unlinking && <ConfirmRow
      columns={columns}
      label={`Unlink @${unlinking.login} on ${host}?`}
      message={`Jidoka no longer takes @${unlinking.login} on ${host} for ${memberName(member)}`}
      confirmLabel="Unlink account"
      busyLabel="Unlinking"
      busy={mine === `unlink:${host}`}
      onConfirm={() => answer(() => team.unlinkAccount(member.id, host))}
      onCancel={confirm.keep}
    />}
  </>;
}

// MembersTable lists everyone on the team: who they are, their accounts on
// each forge when there is more than GitHub, their role, when they were last
// seen, and turning their access off and on. The last active admin can be
// neither demoted nor disabled. A phone shows the accounts and leaves linking
// them to a wider screen.
export function MembersTable({ members, linkable, me, team, confirm }: { members: Member[]; linkable: string[]; me?: GetMeResponse; team: Team; confirm: Confirm }) {
  const signedIn = signedInProfile(me);
  const activeAdmins = members.filter(member => member.role === UserRole.ADMIN && !member.disabledAt).length;
  const accounts = showsAccounts(members, linkable) ? linkable : null;
  return <Table label="Members" flush>
    <TableHeader className="static">
      <TableRow>
        <TableHead>Member</TableHead>
        <TableHead className="max-xl:hidden">Email</TableHead>
        {accounts && <TableHead className="max-sm:hidden">Forge accounts</TableHead>}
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
        accounts={accounts}
        team={team}
        confirm={confirm}
      />)}
    </TableBody>
  </Table>;
}
