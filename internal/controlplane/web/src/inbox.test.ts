import { expect, test, vi } from "vitest";
import type { JsonObject } from "@bufbuild/protobuf";
import { connectReply, connectRequest, isJobsCall, job, JobSort, JobState, me as meMessage, UserRole } from "./test-fixtures";

import { canDecideGates, decideGate, failedWindowMillis, inboxItems, inboxRequest, viewerHandle } from "@/inbox";

const now = Date.parse("2026-06-01T12:00:00Z");
const me = meMessage({ user: { githubLogin: "maya" } });
const tokenMe = (name: string) => meMessage({ tokenName: name });
const gate = (id: string, since: string) => job({ id, state: JobState.WAITING, createdBy: "deploy-bot", updatedAt: since, gate: { step: "approve", waitingSince: since } });
const failed = (id: string, by: string, at: string) => job({ id, state: JobState.FAILED, createdBy: by, updatedAt: at });

test("the inbox asks for the waiting and failed jobs, the most recently changed first", () => {
  expect(inboxRequest).toStrictEqual({ states: [JobState.WAITING, JobState.FAILED], sort: JobSort.UPDATED, limit: 100 });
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
  expect(items.map(item => [item.kind, item.job.id])).toStrictEqual([
    ["gate", "t_gate_old"], ["gate", "t_gate_new"], ["failed", "t_new_mine"], ["failed", "t_old_mine"],
  ]);
});

test("a failure leaves the inbox a week after it happened", () => {
  const edge = new Date(now - failedWindowMillis).toISOString();
  const older = new Date(now - failedWindowMillis - 1000).toISOString();
  const items = inboxItems([failed("t_edge", "maya", edge), failed("t_older", "maya", older)], { me, role: UserRole.ADMIN, now });
  expect(items.map(item => item.job.id)).toStrictEqual(["t_edge"]);
});

test("a viewer cannot decide gates, so none wait on them", () => {
  expect(canDecideGates(UserRole.VIEWER)).toBe(false);
  for (const role of [UserRole.ADMIN, UserRole.MEMBER]) expect(canDecideGates(role), String(role)).toBe(true);
  expect(inboxItems([gate("t_gate", "2026-06-01T11:00:00Z")], { me, role: UserRole.VIEWER, now })).toStrictEqual([]);
});

test("a token's failures are found by the token's name", () => {
  expect(viewerHandle(tokenMe("ci-bot"))).toBe("ci-bot");
  expect(viewerHandle(null)).toBe("");
  const items = inboxItems([failed("t_1", "ci-bot", "2026-06-01T11:00:00Z")], { me: tokenMe("ci-bot"), role: UserRole.ADMIN, now });
  expect(items.map(item => item.kind)).toStrictEqual(["failed"]);
  expect(inboxItems([failed("t_1", "", "2026-06-01T11:00:00Z")], { me: null, role: UserRole.ADMIN, now }), "nobody signed in owns an anonymous job").toStrictEqual([]);
});

test("decideGate sends the decision, with the reason only when there is one", async context => {
  const calls: [string, string | undefined, JsonObject][] = [];
  vi.spyOn(globalThis, "fetch").mockImplementation(async (url, init) => {
    calls.push([String(url).replace(/\?.*/, ""), init?.method, connectRequest(url, init)]);
    return connectReply({});
  });
  await decideGate("t/1", "approve");
  await decideGate("t_2", "deny", "  not before the freeze  ");
  await decideGate("t_3", "approve", "   ");
  expect(calls.every(([url]) => isJobsCall(url, "ApproveGate") || isJobsCall(url, "DenyGate"))).toBeTruthy();
  expect(calls).toStrictEqual([
    ["/api/jidoka.v1.JobService/ApproveGate", "POST", { jobId: "t/1" }],
    ["/api/jidoka.v1.JobService/DenyGate", "POST", { jobId: "t_2", reason: "not before the freeze" }],
    ["/api/jidoka.v1.JobService/ApproveGate", "POST", { jobId: "t_3" }],
  ]);
  // An action the type refuses, to reach the guard that refuses it at run time.
  await expect(decideGate("t_4", "delete" as Parameters<typeof decideGate>[1])).rejects.toThrow(/unknown gate decision/);
});
