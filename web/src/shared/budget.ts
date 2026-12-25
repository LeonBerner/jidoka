import type { Budget, OverBudget } from "@/gen/jidoka/v1/jobs_pb";
import { formatUSD } from "./stats";

export type BudgetFields = { tokens: string; usd: string };

export type BudgetInit = { tokens?: bigint; usd?: number };

export function toBudget(tokens: string, usd: string): { budget?: BudgetInit; problem?: string } {
  const budget: BudgetInit = {};
  if (tokens.trim()) {
    if (!/^\d+$/.test(tokens.trim())) return { problem: "Tokens must be a whole number from 0 up." };
    budget.tokens = BigInt(tokens.trim());
  }
  if (usd.trim()) {
    const dollars = Number(usd.trim());
    if (!Number.isFinite(dollars) || dollars < 0) return { problem: "Dollars must be a number from 0 up." };
    budget.usd = dollars;
  }
  if (budget.tokens === undefined && budget.usd === undefined) return { problem: "Give tokens, dollars or both." };
  return { budget };
}

export function readOptionalBudget(fields: BudgetFields): { budget?: BudgetInit; problem?: string } {
  if (!fields.tokens.trim() && !fields.usd.trim()) return {};
  return toBudget(fields.tokens, fields.usd);
}

export function budgetFields(budget?: Budget): BudgetFields {
  return { tokens: budget?.tokens === undefined ? "" : String(budget.tokens), usd: budget?.usd === undefined ? "" : String(budget.usd) };
}

export const noBudget: BudgetFields = { tokens: "", usd: "" };

export function budgetAmount(unit: string, amount: number): string {
  if (unit === "usd") return formatUSD(amount);
  const short = (value: number) => String(Math.round(value * 10) / 10);
  if (amount < 1000) return `${short(amount)} tokens`;
  if (amount < 1_000_000) return `${short(amount / 1000)}k tokens`;
  return `${short(amount / 1_000_000)}M tokens`;
}

export function isDaily(over: OverBudget): boolean {
  return over.scope === "project" || over.scope === "automation";
}

export function overBudgetLine(over: OverBudget): string {
  const spent = budgetAmount(over.unit, over.spent);
  const limit = budgetAmount(over.unit, over.limit);
  if (isDaily(over)) return `The ${over.scope} has spent ${spent} of its daily ${limit} today (UTC), so the run did not start.`;
  if (!over.step) return `The job has spent ${spent} of its ${limit}, so the run did not start.`;
  return `${over.step} spent ${spent} of ${over.scope === "step" ? "its own" : "the job's"} ${limit}.`;
}

export function raisedBudget(over: OverBudget, budget?: Budget): { tokens: string; usd: string } {
  const raised = { tokens: budget?.tokens === undefined ? "" : String(budget.tokens), usd: budget?.usd === undefined ? "" : String(budget.usd) };
  if (over.limit <= 0) return raised;
  if (over.unit === "tokens") raised.tokens = String(Math.ceil(over.limit * 2));
  if (over.unit === "usd") raised.usd = (Math.ceil(over.limit * 200) / 100).toFixed(2);
  return raised;
}

export function dailyLine(over: OverBudget): string {
  return over.scope === "project"
    ? "Run it again tomorrow, or once an admin raises the project’s daily budget in Settings."
    : "Run it again tomorrow, or once someone raises the automation’s daily budget.";
}
