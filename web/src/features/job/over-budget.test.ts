import { expect, test } from "vitest";
import React from "react";
import { job, JobService, JobState, listJobs, me as meMessage, UserRole } from "@/testing/fixtures";
import { create } from "@bufbuild/protobuf";
import { BudgetSchema, OverBudgetSchema } from "@/gen/jidoka/v1/jobs_pb";
import { mockApi } from "@/testing/api";
import { buttonNamed, click, query, render, setValue } from "@/testing/dom";

import { inboxItems } from "@/shared/inbox";
import { HomePage } from "@/features/home/home-page";
import { toBudget } from "@/shared/budget";
import { budgetAmount, dailyLine, isDaily, overBudgetLine, raisedBudget } from "./over-budget";

const now = Date.parse("2026-06-01T12:00:00Z");
const me = meMessage({ user: { githubLogin: "maya" } });
const fields = { scope: "job", unit: "tokens", limit: 2_000_000, spent: 2_100_000, step: "implement" };
const over = create(OverBudgetSchema, fields);
const overWith = (change: Partial<typeof fields>) => create(OverBudgetSchema, { ...fields, ...change });
const overBudget = (id: string, source: string, by: string) => job({ id, state: JobState.FAILED, source, createdBy: by, updatedAt: "2026-06-01T11:00:00Z", overBudget: fields });

test("an automation's job over budget waits on every member and admin, and a person's on them", () => {
  const jobs = [overBudget("j_nightly", "schedule", "schedule"), overBudget("j_linked", "trigger", "trigger"), overBudget("j_mine", "web", "maya"), overBudget("j_theirs", "web", "omar")];
  const kinds = (role: UserRole) => inboxItems(jobs, { me, role, now }).map(item => [item.kind, item.job.id]);
  for (const role of [UserRole.ADMIN, UserRole.MEMBER]) {
    expect(kinds(role), String(role)).toStrictEqual([["budget", "j_nightly"], ["budget", "j_linked"], ["budget", "j_mine"]]);
  }
  expect(kinds(UserRole.VIEWER), "a viewer cannot run it again, so it is their failure").toStrictEqual([["failed", "j_mine"]]);
});

test("an over-budget line says what was spent against which cap", () => {
  expect(overBudgetLine(over)).toBe("implement spent 2.1M tokens of the job's 2M tokens.");
  expect(overBudgetLine(overWith({ scope: "step", unit: "usd", limit: 2, spent: 2.5 }))).toBe("implement spent $2.50 of its own $2.00.");
  expect(overBudgetLine(overWith({ step: "", spent: 2_000_000 }))).toBe("The job has spent 2M tokens of its 2M tokens, so the run did not start.");
  expect(overBudgetLine(overWith({ scope: "project", step: "", unit: "usd", limit: 5, spent: 5.5 }))).toBe("The project has spent $5.50 of its daily $5.00 today (UTC), so the run did not start.");
  expect(overBudgetLine(overWith({ scope: "automation", step: "", spent: 2_000_000 }))).toBe("The automation has spent 2M tokens of its daily 2M tokens today (UTC), so the run did not start.");
  expect(budgetAmount("tokens", 850_000)).toBe("850k tokens");
  expect(budgetAmount("tokens", 999)).toBe("999 tokens");
});

test("the raised budget is twice the cap hit and keeps the job's other unit", () => {
  expect(raisedBudget(over)).toStrictEqual({ tokens: "4000000", usd: "" });
  expect(raisedBudget(overWith({ unit: "usd", limit: 2.5 }), create(BudgetSchema, { tokens: 10n }))).toStrictEqual({ tokens: "10", usd: "5.00" });
  expect(toBudget("4000000", "")).toStrictEqual({ budget: { tokens: 4_000_000n } });
  expect(toBudget("", "").problem).toBe("Give tokens, dollars or both.");
  expect(toBudget("1.5", "").problem).toMatch(/whole number/);
  expect(toBudget("", "-1").problem).toMatch(/from 0 up/);
});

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

test("a daily budget is raised where it is set, not on the job", () => {
  expect(isDaily(overWith({ scope: "job" }))).toBe(false);
  expect(isDaily(overWith({ scope: "project", step: "" }))).toBe(true);
  expect(dailyLine(overWith({ scope: "project", step: "" }))).toContain("in Settings");
  expect(dailyLine(overWith({ scope: "automation", step: "" }))).toContain("automation’s daily budget");
});
