import type { Budget } from "@/gen/jidoka/v1/jobs_pb";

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
