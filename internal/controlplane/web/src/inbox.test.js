import assert from "node:assert/strict";
import test from "node:test";
import { connectReply, contract, connectRequest, isJobsCall } from "./test-fixtures.js";
import { testVite } from "./test-vite.js";

const { JobSort, JobState, UserRole, job } = await contract();
const { canDecideGates, decideGate, failedWindowMillis, inboxItems, inboxRequest, viewerHandle } = await (await testVite()).ssrLoadModule("/src/inbox.ts");

const now = Date.parse("2026-06-01T12:00:00Z");
const me = { role: UserRole.ADMIN, identity: { case: "user", value: { githubLogin: "maya" } } };
const tokenMe = name => ({ role: UserRole.ADMIN, identity: { case: "tokenName", value: name } });
const gate = (id, since) => job({ id, state: JobState.WAITING, createdBy: "deploy-bot", updatedAt: since, gate: { step: "approve", waitingSince: since } });
const failed = (id, by, at) => job({ id, state: JobState.FAILED, createdBy: by, updatedAt: at });

test("the inbox asks for the waiting and failed jobs, the most recently changed first", () => {
  assert.deepEqual(inboxRequest, { states: [JobState.WAITING, JobState.FAILED], sort: JobSort.UPDATED, limit: 100 });
});

test("the inbox holds every gate, longest waiting first, then my failed jobs, newest first", () => {
  const jobs = [
    failed("t_old_mine", "maya", "2026-05-31T09:00:00Z"),
    gate("t_gate_new", "2026-06-01T11:00:00Z"),
    failed("t_theirs", "omar", "2026-06-01T11:30:00Z"),
    failed("t_new_mine", "maya", "2026-06-01T10:00:00Z"),
    gate("t_gate_old", "2026-06-01T08:00:00Z"),
  ];
  const items = inboxItems(jobs, { me, role: UserRole.ADMIN, now });
  assert.deepEqual(items.map(item => [item.kind, item.job.id]), [
    ["gate", "t_gate_old"], ["gate", "t_gate_new"], ["failed", "t_new_mine"], ["failed", "t_old_mine"],
  ]);
});

test("a failure leaves the inbox a week after it happened", () => {
  const edge = new Date(now - failedWindowMillis).toISOString();
  const older = new Date(now - failedWindowMillis - 1000).toISOString();
  const items = inboxItems([failed("t_edge", "maya", edge), failed("t_older", "maya", older)], { me, role: UserRole.ADMIN, now });
  assert.deepEqual(items.map(item => item.job.id), ["t_edge"]);
});

test("a viewer cannot decide gates, so none wait on them", () => {
  assert.equal(canDecideGates(UserRole.VIEWER), false);
  for (const role of [UserRole.ADMIN, UserRole.MEMBER]) assert.equal(canDecideGates(role), true, role);
  assert.deepEqual(inboxItems([gate("t_gate", "2026-06-01T11:00:00Z")], { me, role: UserRole.VIEWER, now }), []);
});

test("a token's failures are found by the token's name", () => {
  assert.equal(viewerHandle(tokenMe("ci-bot")), "ci-bot");
  assert.equal(viewerHandle(null), "");
  const items = inboxItems([failed("t_1", "ci-bot", "2026-06-01T11:00:00Z")], { me: tokenMe("ci-bot"), role: UserRole.ADMIN, now });
  assert.deepEqual(items.map(item => item.kind), ["failed"]);
  assert.deepEqual(inboxItems([failed("t_1", "", "2026-06-01T11:00:00Z")], { me: null, role: UserRole.ADMIN, now }), [], "nobody signed in owns an anonymous job");
});

test("decideGate sends the decision, with the reason only when there is one", async context => {
  const calls = [];
  context.mock.method(globalThis, "fetch", async (url, init) => {
    calls.push([String(url).replace(/\?.*/, ""), init.method, connectRequest(url, init)]);
    return connectReply({});
  });
  await decideGate("t/1", "approve");
  await decideGate("t_2", "deny", "  not before the freeze  ");
  await decideGate("t_3", "approve", "   ");
  assert.ok(calls.every(([url]) => isJobsCall(url, "ApproveGate") || isJobsCall(url, "DenyGate")));
  assert.deepEqual(calls, [
    ["/api/jidoka.v1.JobService/ApproveGate", "POST", { jobId: "t/1" }],
    ["/api/jidoka.v1.JobService/DenyGate", "POST", { jobId: "t_2", reason: "not before the freeze" }],
    ["/api/jidoka.v1.JobService/ApproveGate", "POST", { jobId: "t_3" }],
  ]);
  await assert.rejects(decideGate("t_4", "delete"), /unknown gate decision/);
});
