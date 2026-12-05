// What tests need to stand in for the control plane's Connect API: messages as
// the generated client hands them over, and replies as its transport reads
// them. Not a test file, so `node --test src/*.test.js` does not run it.
import { timestampFromMs } from "@bufbuild/protobuf/wkt";

// at is a protobuf Timestamp for an ISO string, a Date or milliseconds.
export function at(value) {
  return timestampFromMs(typeof value === "number" ? value : Date.parse(value instanceof Date ? value.toISOString() : value));
}

// A Runner message, with what the generated type fills in left empty.
export function runner({ lastContact, jobs = [], ...rest }) {
  return { name: "", kind: "", harnesses: [], labels: [], probed: false, slots: 0, ...rest, lastContact: lastContact === undefined ? undefined : at(lastContact), jobs: jobs.map(runnerJob) };
}

// A RunnerJob message.
export function runnerJob({ startedAt, stepStartedAt, ...rest }) {
  return { runId: "", jobId: "", title: "", step: "", action: "", pipeline: "", harness: "", model: "", agents: [], ...rest, startedAt: startedAt === undefined ? undefined : at(startedAt), stepStartedAt: stepStartedAt === undefined ? undefined : at(stepStartedAt) };
}

// A RunQueue message.
export function runQueue({ oldestQueuedAt, ...rest } = {}) {
  const { blocked = [], ...counts } = rest;
  return {
    waiting: 0,
    ...counts,
    blocked: blocked.map(wait => ({ harnesses: [], labels: [], waiting: 0, ...wait })),
    oldestQueuedAt: oldestQueuedAt === undefined ? undefined : at(oldestQueuedAt),
  };
}

// isListRunners matches the request the web app makes for the fleet.
export const isListRunners = url => String(url).startsWith("/api/jidoka.v1.RunnerService/ListRunners");

// connectReply answers a Connect call with message, written as protobuf JSON:
// camelCase names and RFC 3339 timestamps.
export function connectReply(message = {}) {
  return new Response(JSON.stringify(message), { status: 200, headers: { "Content-Type": "application/json" } });
}

// connectFailure answers a Connect call with an error, as the control plane
// does: an HTTP status that follows the code, and the code and message in JSON.
export function connectFailure(code, message) {
  const status = { unauthenticated: 401, permission_denied: 403, not_found: 404, failed_precondition: 400, internal: 500 }[code] ?? 500;
  return new Response(JSON.stringify({ code, message }), { status, headers: { "Content-Type": "application/json" } });
}
