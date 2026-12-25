import { expect, test } from "vitest";
import React from "react";
import { job, JobService, JobSort, JobState, listJobs, me as meMessage, UserRole } from "@/testing/fixtures";
import { mockApi } from "@/testing/api";
import { buttonNamed, click, query, render, setValue } from "@/testing/dom";

import { canDecideGates, failedWindowMillis, inboxItems, inboxRequest, viewerHandle } from "./inbox";
import { HomePage } from "@/features/home/home-page";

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

test("a held push waits on everyone who may run jobs, and stays its starter's failure for a viewer", () => {
  const push = (id: string, by: string, at: string) => job({ id, state: JobState.FAILED, createdBy: by, updatedAt: at, heldPush: { step: "publish", findings: ["changes protected path go.mod"] } });
  const jobs = [
    failed("j_mine", "maya", "2026-06-01T10:00:00Z"),
    push("j_push_new", "maya", "2026-06-01T11:00:00Z"),
    push("j_push_old", "nightly", "2026-06-01T09:00:00Z"),
    push("j_push_stale", "nightly", "2026-05-01T09:00:00Z"),
    held("j_held", "2026-06-01T11:30:00Z"),
  ];
  const kinds = (role: UserRole) => inboxItems(jobs, { me, role, now }).map(item => [item.kind, item.job.id]);
  expect(kinds(UserRole.MEMBER)).toStrictEqual([["hold", "j_held"], ["push", "j_push_old"], ["push", "j_push_new"], ["failed", "j_mine"]]);
  expect(kinds(UserRole.VIEWER)).toStrictEqual([["failed", "j_push_new"], ["failed", "j_mine"]]);
});

test("a held push on Home shows what was found and is allowed after a look at it", async () => {
  const api = mockApi().on(JobService.method.rerunJob, () => ({})).on(JobService.method.listJobs, () => listJobs());
  const pushed = job({ id: "j_1", title: "Bump Go", state: JobState.FAILED, updatedAt: "2026-06-01T11:00:00Z", heldPush: { step: "publish", findings: ["changes protected path go.mod", "changes 140 files, over the limit of 100"] } });
  const fleet = { runners: [], loaded: true, error: "" };
  await render(React.createElement(HomePage, { inbox: { items: inboxItems([pushed], { me, role: UserRole.ADMIN, now }), loaded: true, error: "", retrying: false }, fleet }));
  const row = query('[data-inbox-push="j_1"]');
  expect(row.textContent).toMatch(/Push held/);
  expect(row.textContent).toMatch(/changes protected path go\.mod/);
  await click(buttonNamed("Allow this push", row));
  expect(api.calls(JobService.method.rerunJob), "nothing is allowed before the person confirms").toHaveLength(0);
  const dialog = query("[data-allow-push-dialog]", document.body);
  expect(dialog.textContent).toMatch(/changes 140 files, over the limit of 100/);
  await click(buttonNamed("Allow and run again", dialog));
  expect(api.calls(JobService.method.rerunJob).map(call => [call.http, call.wire])).toStrictEqual([["POST", { jobId: "j_1", fromStep: "publish", allowHeldPush: true }]]);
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
