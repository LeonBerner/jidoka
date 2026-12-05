import React from "react";
import { Link2, LoaderCircle, Trash2 } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow, TableRowHead } from "@/components/ui/table";
import { dayLabel } from "../../settings.js";
import { ConfirmRow } from "../confirm-row.jsx";
import { displayRole, inviteTarget } from "../people.js";

const columns = 4;

function InviteRow({ invite, team, confirm }) {
  const { busy } = team;
  const { asking } = confirm;
  const locked = Boolean(busy || asking);
  const mine = busy?.id === invite.id ? busy.kind : "";
  const target = inviteTarget(invite);
  const revokeKey = `revoke:${invite.id}`;

  async function revoke() {
    if (await team.revokeInvite(invite.id)) confirm.close();
  }

  return <>
    <TableRow data-invite={invite.id}>
      <TableRowHead className="py-2 font-normal">
        <div className="flex min-w-0 flex-col">
          <span className="truncate font-medium text-text-primary">{target.name}</span>
          <span className="text-xs text-text-secondary">{target.kind}<span className="sm:hidden">, {displayRole(invite.role)}</span><span className="xl:hidden">, expires {dayLabel(invite.expires_at)}</span></span>
        </div>
      </TableRowHead>
      <TableCell className="max-sm:hidden"><Badge>{displayRole(invite.role)}</Badge></TableCell>
      <TableCell className="whitespace-nowrap text-text-secondary max-xl:hidden"><time dateTime={invite.expires_at}>{dayLabel(invite.expires_at)}</time></TableCell>
      <TableCell className="py-2 text-right">
        <span className="inline-flex items-center justify-end gap-2">
          <Button variant="ghost" size="sm" disabled={locked} aria-busy={mine === "regenerate" || undefined} aria-label={`New link for ${target.name}`} onClick={() => team.regenerateInvite(invite.id)}>
            {mine === "regenerate" ? <LoaderCircle className="motion-safe:animate-spin-running" aria-hidden="true" /> : <Link2 aria-hidden="true" />}
            <span className="max-sm:sr-only">{mine === "regenerate" ? "Making link" : "New link"}</span>
          </Button>
          <Button ref={confirm.trigger(revokeKey)} variant="ghost" size="sm" disabled={locked} aria-label={`Revoke the invite for ${target.name}`} onClick={() => confirm.ask(revokeKey)}>
            <Trash2 aria-hidden="true" /><span className="max-sm:sr-only">Revoke</span>
          </Button>
        </span>
      </TableCell>
    </TableRow>
    {asking?.key === revokeKey && <ConfirmRow
      columns={columns}
      label={`Revoke the invite for ${target.name}?`}
      message="Its link stops working"
      confirmLabel="Revoke invite"
      busyLabel="Revoking"
      busy={mine === "revoke"}
      onConfirm={revoke}
      onCancel={confirm.keep}
    />}
  </>;
}

// InvitesTable lists the invites no one has accepted yet. A new link replaces
// a lost one; revoking an invite stops its link working.
export function InvitesTable({ invites, team, confirm }) {
  return <Table label="Pending invites" flush>
    <TableHeader className="static">
      <TableRow>
        <TableHead>Invitee</TableHead>
        <TableHead className="max-sm:hidden">Role</TableHead>
        <TableHead className="max-xl:hidden">Expires</TableHead>
        <TableHead className="text-right"><span className="sr-only">Actions</span></TableHead>
      </TableRow>
    </TableHeader>
    <TableBody>
      {invites.map(invite => <InviteRow key={invite.id} invite={invite} team={team} confirm={confirm} />)}
    </TableBody>
  </Table>;
}
