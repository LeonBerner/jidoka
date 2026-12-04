import { api } from "./api.js";

// The inbox is what waits on the person signed in: every job paused at a gate
// they may decide, then every job they started that failed in the last week.
// It is worked out here from one ticket list, so the nav count, the Inbox
// page and the command palette all say the same thing.

// inboxPath is the one request behind the inbox: waiting and failed jobs, the
// most recently changed first.
export const inboxPath = "/api/v1/tickets?state=waiting,failed&sort=updated&limit=100";

// failedWindowMillis is how long a failed job stays in its starter's inbox. A
// rerun moves it out sooner; after a week it is history, and the Jobs list's
// Failed filter still has it.
export const failedWindowMillis = 7 * 24 * 60 * 60 * 1000;

// canDecideGates reports whether a role may approve or deny a gate. The API
// lets anyone with run access decide; a viewer reads only.
export function canDecideGates(role) {
  return role !== "viewer";
}

// viewerHandle is the name the API records in a job's created_by for the
// person signed in: the GitHub login, or the token's name.
export function viewerHandle(me) {
  return me?.user?.github_login || me?.token_name || "";
}

// inboxItems turns the inbox request's tickets into the inbox, as
// { kind: "gate" | "failed", ticket, since }. Gates come first, the longest
// waiting on top; then failures, the newest on top.
export function inboxItems(tickets = [], { me, role, now = Date.now() } = {}) {
  const handle = viewerHandle(me);
  const gates = canDecideGates(role)
    ? tickets.filter(ticket => ticket.state === "waiting").map(ticket => ({ kind: "gate", ticket, since: ticket.gate?.waiting_since || ticket.updated_at }))
    : [];
  const failed = handle
    ? tickets
      .filter(ticket => ticket.state === "failed" && ticket.created_by === handle && now - Date.parse(ticket.updated_at) <= failedWindowMillis)
      .map(ticket => ({ kind: "failed", ticket, since: ticket.updated_at }))
    : [];
  const at = item => Date.parse(item.since) || 0;
  return [...gates.sort((a, b) => at(a) - at(b)), ...failed.sort((a, b) => at(b) - at(a))];
}

// decideGate approves or denies the gate a job waits at, with an optional
// reason. The job page, the Inbox and the command palette all decide through
// it, so they send the same request.
export async function decideGate(ticketID, action, reason = "") {
  if (action !== "approve" && action !== "deny") throw new Error(`unknown gate decision ${action}`);
  const trimmed = reason.trim();
  return api(`/api/v1/tickets/${encodeURIComponent(ticketID)}/${action}`, trimmed ? { method: "POST", body: { reason: trimmed } } : { method: "POST" });
}
