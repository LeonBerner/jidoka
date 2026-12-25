import { expect, test } from "vitest";
import React from "react";
import { job, JobService, JobState, listJobs, me as meMessage, UserRole } from "@/testing/fixtures";
import { mockApi } from "@/testing/api";
import { buttonNamed, click, query, render, setValue } from "@/testing/dom";
import { inboxItems } from "@/shared/inbox";
import { HomePage } from "./home-page";
import { create } from "@bufbuild/protobuf";
import { OverBudgetSchema } from "@/gen/jidoka/v1/jobs_pb";

const now = Date.parse("2026-06-01T12:00:00Z");
const me = meMessage({ user: { githubLogin: "maya" } });

const gate = (id: string, since: string) => job({ id, state: JobState.WAITING, createdBy: "deploy-bot", updatedAt: since, gate: { step: "approve", waitingSince: since } });

const held = (id: string, since: string, waitsForChecks = false) => job({ id, state: JobState.PR_READY, updatedAt: since, pullRequest: { number: 7, stateChangedAt: since, waitsForChecks } });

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

const fields = { scope: "job", unit: "tokens", limit: 2_000_000, spent: 2_100_000, step: "implement" };
const over = create(OverBudgetSchema, fields);

const overBudget = (id: string, source: string, by: string) => job({ id, state: JobState.FAILED, source, createdBy: by, updatedAt: "2026-06-01T11:00:00Z", overBudget: fields });

test("Run again on a job over budget sends the raised budget", async () => {
  const api = mockApi().on(JobService.method.rerunJob, () => ({})).on(JobService.method.listJobs, () => listJobs());
  const nightly = overBudget("j_1", "schedule", "schedule");
  const fleet = { runners: [], loaded: true, error: "" };
  await render(React.createElement(HomePage, { inbox: { items: inboxItems([nightly], { me, role: UserRole.MEMBER, now }), loaded: true, error: "", retrying: false }, fleet }));
  const row = query('[data-inbox-budget="j_1"]');
  expect(row.textContent).toMatch(/Over budget/);
  expect(row.textContent).toMatch(/implement spent 2\.1M tokens of the job's 2M tokens\./);
  await click(buttonNamed("Run again with a higher budget", row));
  const dialog = query("[data-raise-budget-dialog]", document.body);
  expect((query("[data-budget-tokens]", dialog) as HTMLInputElement).value).toBe("4000000");
  await setValue(query("[data-budget-usd]", dialog) as HTMLInputElement, "12.5");
  await click(buttonNamed("Run again", dialog));
  expect(api.calls(JobService.method.rerunJob).map(call => call.wire)).toStrictEqual([{ jobId: "j_1", fromStep: "implement", budget: { tokens: "4000000", usd: 12.5 } }]);
});
