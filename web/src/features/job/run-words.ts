import type { Run } from "@/gen/jidoka/v1/jobs_pb";
import { timestampMillis } from "@/shared/timestamp";
import { formatTokens } from "@/shared/stats";
import { formatDuration } from "@/shared/jobs";
import { spend, type RunOutcome, type StepView, type Repeat, type Spend } from "@/shared/step-log";

export function repeatWords(repeat: Repeat): string {
  return `${repeat.tool} ${repeat.failed ? "failed the same way" : "got the same result"} ${repeat.count} times`;
}

export function shortSha(sha: string): string {
  return sha.slice(0, 7);
}

export function runDuration(run: Pick<Run, "startedAt" | "endedAt">, now = Date.now()): string {
  const start = timestampMillis(run.startedAt);
  const end = run.endedAt ? timestampMillis(run.endedAt) : now;
  if (!run.startedAt || !Number.isFinite(start) || !Number.isFinite(end)) return "";
  return formatDuration(Math.max(0, end - start));
}

export function gateDecisionNote(step: Pick<StepView, "decidedBy" | "reason"> | undefined): string {
  if (!step) return "";
  const parts = [];
  if (step.decidedBy) parts.push(`by ${step.decidedBy}`);
  if (step.reason) parts.push(step.reason);
  return parts.join(": ");
}

export function runSpend(results: Spend[] = []): string {
  let tokens = 0;
  let costUsd: number | undefined;
  let costUnknown = false;
  for (const result of results) {
    tokens += Number(result.tokens ?? 0);
    if (result.costUsd !== undefined) costUsd = (costUsd ?? 0) + result.costUsd;
    costUnknown ||= Boolean(result.costUnknown);
  }
  return spend({ tokens, costUsd, costUnknown });
}

export function runContext(results: { contextTokens?: number | bigint }[] = []): string {
  const tokens = results.reduce((sum, result) => sum + Number(result.contextTokens ?? 0), 0);
  return tokens > 0 ? `~${formatTokens(tokens)} context tokens` : "";
}

export function spendTitle(unknown: boolean): string | undefined {
  return unknown ? "An agent here reports no cost, so its spend is not counted" : undefined;
}

export function noStepsNote(status: RunOutcome, loaded: boolean): string {
  if (status === "queued") return "No step has started.";
  if (!loaded) return "Loading steps";
  return status === "running" ? "No step has started." : "No steps ran.";
}

export const contextTitle = "What Jidoka gives each agent before its task: its instructions with the factory’s rules and skills index, the router skill, and the repository’s CLAUDE.md and AGENTS.md. Estimated at 4 bytes a token.";
