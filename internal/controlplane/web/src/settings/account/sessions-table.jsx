import React from "react";
import { LoaderCircle, LogOut } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow, TableRowHead } from "@/components/ui/table";
import { relativeTime } from "../../display.jsx";
import { dayLabel } from "../../settings.js";
import { ConfirmRow } from "../confirm-row.jsx";
import { deviceName } from "../people.js";

const columns = 5;

function SessionRow({ session, busyID, confirm, onRevoke }) {
  const device = deviceName(session.user_agent);
  const revoking = busyID === session.id;
  const key = `revoke:${session.id}`;
  const locked = Boolean(busyID || confirm.asking);
  // Revoking the session this page runs in signs you out, so it asks first.
  const revoke = () => (session.current ? confirm.ask(key) : onRevoke(session));
  const lastSeen = <time dateTime={session.last_seen_at} title={new Date(session.last_seen_at).toUTCString()}>{relativeTime(session.last_seen_at)}</time>;

  return <>
    <TableRow data-session={session.id} data-current={session.current || undefined}>
      <TableRowHead className="py-2 font-normal">
        <div className="flex min-w-0 flex-col">
          <span className="flex min-w-0 flex-wrap items-center gap-2">
            <span className="font-medium break-words text-text-primary">{device}</span>
            {session.current && <Badge>This browser</Badge>}
          </span>
          <span className="text-xs text-text-secondary sm:hidden">Last active {lastSeen}</span>
        </div>
      </TableRowHead>
      <TableCell className="whitespace-nowrap max-sm:hidden">{lastSeen}</TableCell>
      <TableCell className="text-text-secondary max-md:hidden">{session.ip_address}</TableCell>
      <TableCell className="whitespace-nowrap text-text-secondary max-md:hidden"><time dateTime={session.created_at}>{dayLabel(session.created_at)}</time></TableCell>
      <TableCell className="text-right">
        <Button ref={confirm.trigger(key)} variant="ghost" size="sm" disabled={locked} aria-busy={(revoking && !session.current) || undefined} aria-label={`Sign out ${device}${session.current ? ", this browser" : ""}`} onClick={revoke}>
          {revoking && !session.current ? <LoaderCircle className="motion-safe:animate-spin-running" aria-hidden="true" /> : <LogOut aria-hidden="true" />}
          {revoking && !session.current ? "Signing out" : "Sign out"}
        </Button>
      </TableCell>
    </TableRow>
    {confirm.asking?.key === key && <ConfirmRow
      columns={columns}
      label="Sign out this browser?"
      message="You will need to sign in again here"
      confirmLabel="Sign out here"
      busyLabel="Signing out"
      busy={revoking}
      onConfirm={() => onRevoke(session)}
      onCancel={confirm.keep}
    />}
  </>;
}

// SessionsTable lists every browser signed in as you: the device, when it
// was last active, where from and since when. Signing one out ends it there.
export function SessionsTable({ sessions, busyID, confirm, onRevoke }) {
  return <Table label="Sessions" flush>
    <TableHeader className="static">
      <TableRow>
        <TableHead>Device</TableHead>
        <TableHead className="max-sm:hidden">Last active</TableHead>
        <TableHead className="max-md:hidden">IP address</TableHead>
        <TableHead className="max-md:hidden">Signed in</TableHead>
        <TableHead className="text-right"><span className="sr-only">Actions</span></TableHead>
      </TableRow>
    </TableHeader>
    <TableBody>
      {sessions.map(session => <SessionRow key={session.id} session={session} busyID={busyID} confirm={confirm} onRevoke={onRevoke} />)}
    </TableBody>
  </Table>;
}
