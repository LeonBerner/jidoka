import { expect, test } from "vitest";
import { job } from "@/testing/fixtures";
import { create } from "@bufbuild/protobuf";
import { BudgetSchema, OverBudgetSchema } from "@/gen/jidoka/v1/jobs_pb";
import { toBudget } from "@/shared/budget";
import { budgetAmount, dailyLine, isDaily, overBudgetLine, raisedBudget } from "./over-budget";

const fields = { scope: "job", unit: "tokens", limit: 2_000_000, spent: 2_100_000, step: "implement" };
const over = create(OverBudgetSchema, fields);
const overWith = (change: Partial<typeof fields>) => create(OverBudgetSchema, { ...fields, ...change });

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

test("a daily budget is raised where it is set, not on the job", () => {
  expect(isDaily(overWith({ scope: "job" }))).toBe(false);
  expect(isDaily(overWith({ scope: "project", step: "" }))).toBe(true);
  expect(dailyLine(overWith({ scope: "project", step: "" }))).toContain("in Settings");
  expect(dailyLine(overWith({ scope: "automation", step: "" }))).toContain("automation’s daily budget");
});
