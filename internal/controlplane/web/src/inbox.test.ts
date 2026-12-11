import { expect, test } from "vitest";
import React from "react";
import { job, JobService, JobSort, JobState, listJobs, me as meMessage, UserRole } from "./test-fixtures";
import { mockApi } from "./test-api";
import { buttonNamed, click, query, render, setValue } from "./test-dom";

import { canDecideGates, failedWindowMillis, inboxItems, inboxRequest, viewerHandle } from "@/inbox";
import { HomePage } from "@/home/home-page";

const now = Date.parse("2026-06-01T12:00:00Z");
const me = meMessage({ user: { githubLogin: "maya" } });
const tokenMe = (name: string) => meMessage({ tokenName: name });
const gate = (id: string, since: string) => job({ id, state: JobState.WAITING, createdBy: "deploy-bot", updatedAt: since, gate: { step: "approve", waitingSince: since } });
const failed = (id: string, by: string, at: string) => job({ id, state: JobState.FAILED, createdBy: by, updatedAt: at });

const held = (id: string, since: string, waitsForChecks = false) => job({ id, state: JobState.PR_READY, updatedAt: since, pullRequest: { number: 7, stateChangedAt: since, waitsForChecks } });

test("the inbox asks for the waiting, held and failed jobs, the most recently changed first", () => {
  expect(inboxRequest).toStrictEqual({ states: [JobState.WAITING, JobState.PR_READY, JobState.FAILED], sort: JobSort.UPDATED, limit: 100 });
});

test("the inbox holds every gate, then every pull request held for a person, longest waiting first, then my failed jobs, newest first", () => {
  const jobs = [
    failed("j_old_mine", "maya", "2026-05-31T09:00:00Z"),
    held("j_held_new", "2026-06-01T09:00:00Z"),
    gate("j_gate_new", "2026-06-01T11:00:00Z"),
    held("j_checks", "2026-06-01T07:00:00Z", true),
    failed("j_theirs", "omar", "2026-06-01T11:30:00Z"),
    failed("j_new_mine", "maya", "2026-06-01T10:00:00Z"),
    held("j_held_old", "2026-06-01T06:00:00Z"),
    gate("j_gate_old", "2026-06-01T08:00:00Z"),
  ];
  const items = inboxItems(jobs, { me, role: UserRole.ADMIN, now });
  expect(items.map(item => [item.kind, item.job.id]), "a pull request that waits for its checks waits on no one").toStrictEqual([
    ["gate", "j_gate_old"], ["gate", "j_gate_new"], ["hold", "j_held_old"], ["hold", "j_held_new"], ["failed", "j_new_mine"], ["failed", "j_old_mine"],
  ]);
});

test("a failure leaves the inbox a week after it happened", () => {
  const edge = new Date(now - failedWindowMillis).toISOString();
  const older = new Date(now - failedWindowMillis - 1000).toISOString();
  const items = inboxItems([failed("j_edge", "maya", edge), failed("j_older", "maya", older)], { me, role: UserRole.ADMIN, now });
  expect(items.map(item => item.job.id)).toStrictEqual(["j_edge"]);
});

test("a viewer cannot decide gates, so neither gates nor held pull requests wait on them", () => {
  expect(canDecideGates(UserRole.VIEWER)).toBe(false);
  for (const role of [UserRole.ADMIN, UserRole.MEMBER]) expect(canDecideGates(role), String(role)).toBe(true);
  expect(inboxItems([gate("j_gate", "2026-06-01T11:00:00Z"), held("j_held", "2026-06-01T11:00:00Z")], { me, role: UserRole.VIEWER, now })).toStrictEqual([]);
});

test("a token's failures are found by the token's name", () => {
  expect(viewerHandle(tokenMe("ci-bot"))).toBe("ci-bot");
  expect(viewerHandle(null)).toBe("");
  const items = inboxItems([failed("j_1", "ci-bot", "2026-06-01T11:00:00Z")], { me: tokenMe("ci-bot"), role: UserRole.ADMIN, now });
  expect(items.map(item => item.kind)).toStrictEqual(["failed"]);
  expect(inboxItems([failed("j_1", "", "2026-06-01T11:00:00Z")], { me: null, role: UserRole.ADMIN, now }), "nobody signed in owns an anonymous job").toStrictEqual([]);
});

test("a gate on Home sends the decision, with the reason only when there is one", async () => {
  const api = mockApi().on(JobService.method.approveGate, () => ({})).on(JobService.method.denyGate, () => ({})).on(JobService.method.listJobs, () => listJobs());
  const waiting = [gate("t/1", "2026-06-01T11:00:00Z"), gate("j_2", "2026-06-01T11:30:00Z")];
  const fleet = { runners: [], loaded: true, error: "" };
  await render(React.createElement(HomePage, { inbox: { items: inboxItems(waiting, { me, role: UserRole.ADMIN, now }), loaded: true, error: "", retrying: false }, fleet }));
  const row = (id: string) => query(`[data-inbox-gate="${id}"]`);
  await click(buttonNamed("Approve", row("t/1")));
  await setValue(query<HTMLInputElement>("input", row("j_2")), "  not before the freeze  ");
  await click(buttonNamed("Deny", row("j_2")));
  expect(api.calls(JobService.method.approveGate).map(call => [call.http, call.wire])).toStrictEqual([["POST", { jobId: "t/1" }]]);
  expect(api.calls(JobService.method.denyGate).map(call => [call.http, call.wire])).toStrictEqual([["POST", { jobId: "j_2", reason: "not before the freeze" }]]);
  await setValue(query<HTMLInputElement>("input", row("t/1")), "   ");
  await click(buttonNamed("Approve", row("t/1")));
  expect(api.calls(JobService.method.approveGate).map(call => call.wire), "a reason of spaces is no reason").toStrictEqual([{ jobId: "t/1" }, { jobId: "t/1" }]);
});
