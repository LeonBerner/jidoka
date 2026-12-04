import assert from "node:assert/strict";
import test from "node:test";
import { canDecideGates, decideGate, failedWindowMillis, inboxItems, viewerHandle } from "./inbox.js";

const now = Date.parse("2026-06-01T12:00:00Z");
const me = { role: "admin", user: { github_login: "maya" } };
const gate = (id, since) => ({ id, state: "waiting", created_by: "deploy-bot", updated_at: since, gate: { step: "approve", waiting_since: since } });
const failed = (id, by, at) => ({ id, state: "failed", created_by: by, updated_at: at });

test("the inbox holds every gate, longest waiting first, then my failed jobs, newest first", () => {
  const tickets = [
    failed("t_old_mine", "maya", "2026-05-31T09:00:00Z"),
    gate("t_gate_new", "2026-06-01T11:00:00Z"),
    failed("t_theirs", "omar", "2026-06-01T11:30:00Z"),
    failed("t_new_mine", "maya", "2026-06-01T10:00:00Z"),
    gate("t_gate_old", "2026-06-01T08:00:00Z"),
  ];
  const items = inboxItems(tickets, { me, role: "admin", now });
  assert.deepEqual(items.map(item => [item.kind, item.ticket.id]), [
    ["gate", "t_gate_old"], ["gate", "t_gate_new"], ["failed", "t_new_mine"], ["failed", "t_old_mine"],
  ]);
});

test("a failure leaves the inbox a week after it happened", () => {
  const edge = new Date(now - failedWindowMillis).toISOString();
  const older = new Date(now - failedWindowMillis - 1000).toISOString();
  const items = inboxItems([failed("t_edge", "maya", edge), failed("t_older", "maya", older)], { me, role: "admin", now });
  assert.deepEqual(items.map(item => item.ticket.id), ["t_edge"]);
});

test("a viewer cannot decide gates, so none wait on them", () => {
  assert.equal(canDecideGates("viewer"), false);
  for (const role of ["admin", "member", "operator"]) assert.equal(canDecideGates(role), true, role);
  assert.deepEqual(inboxItems([gate("t_gate", "2026-06-01T11:00:00Z")], { me, role: "viewer", now }), []);
});

test("a token's failures are found by the token's name", () => {
  assert.equal(viewerHandle({ token_name: "ci-bot" }), "ci-bot");
  assert.equal(viewerHandle(null), "");
  const items = inboxItems([failed("t_1", "ci-bot", "2026-06-01T11:00:00Z")], { me: { token_name: "ci-bot" }, role: "admin", now });
  assert.deepEqual(items.map(item => item.kind), ["failed"]);
  assert.deepEqual(inboxItems([failed("t_1", "", "2026-06-01T11:00:00Z")], { me: null, role: "admin", now }), [], "nobody signed in owns an anonymous job");
});

test("decideGate posts the decision, with the reason only when there is one", async context => {
  const calls = [];
  const previous = globalThis.fetch;
  context.after(() => { globalThis.fetch = previous; });
  globalThis.fetch = async (url, options) => {
    calls.push([url, options.method, options.body]);
    return { ok: true, status: 200, json: async () => ({}) };
  };
  await decideGate("t/1", "approve");
  await decideGate("t_2", "deny", "  not before the freeze  ");
  await decideGate("t_3", "approve", "   ");
  assert.deepEqual(calls, [
    ["/api/v1/tickets/t%2F1/approve", "POST", undefined],
    ["/api/v1/tickets/t_2/deny", "POST", JSON.stringify({ reason: "not before the freeze" })],
    ["/api/v1/tickets/t_3/approve", "POST", undefined],
  ]);
  await assert.rejects(decideGate("t_4", "delete"), /unknown gate decision/);
});
