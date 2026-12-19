import { useState, type ChangeEvent, type FormEvent } from "react";
import { LoaderCircle, Save } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import type { Budget } from "@/gen/jidoka/v1/jobs_pb";
import { ProjectSource, type Project } from "@/gen/jidoka/v1/setup_pb";
import { budgetFields, readOptionalBudget, type BudgetInit } from "../budget";
import { budgetAmount } from "../job/over-budget";

// dailyBudgetLine says what a daily budget lets a day's runs spend.
export function dailyBudgetLine(budget?: Budget): string {
  const units = [
    budget?.tokens !== undefined && budgetAmount("tokens", Number(budget.tokens)),
    budget?.usd !== undefined && budgetAmount("usd", budget.usd),
  ].filter(Boolean);
  return units.length ? `${units.join(" and ")} a day` : "No daily budget";
}

// A project's daily budget caps what all its runs spend in a UTC day. The
// fields show the saved budget until someone types, and again once it is
// saved. config.yaml's projects are changed there.
export function ProjectDailyBudget({ project, busy, saving, onSave }: { project: Project; busy: boolean; saving: boolean; onSave: (repository: string, budget?: BudgetInit) => Promise<boolean> }) {
  const saved = budgetFields(project.dailyBudget);
  const [draft, setDraft] = useState<{ tokens: string; usd: string } | null>(null);
  if (project.source !== ProjectSource.APP) return <span className="text-xs text-text-secondary" data-daily-budget-line>{dailyBudgetLine(project.dailyBudget)}</span>;
  const fields = draft ?? saved;
  const read = readOptionalBudget(fields);
  const changed = !read.problem && (fields.tokens.trim() !== saved.tokens || fields.usd.trim() !== saved.usd);
  async function submit(event: FormEvent) {
    event.preventDefault();
    if (read.problem) return;
    if (await onSave(project.repository, read.budget)) setDraft(null);
  }
  const set = (unit: "tokens" | "usd") => (event: ChangeEvent<HTMLInputElement>) => setDraft({ ...fields, [unit]: event.target.value });
  return <form onSubmit={submit} className="flex flex-wrap items-center gap-2" data-daily-budget-form>
    <Input aria-label={`Daily tokens for ${project.repository}`} value={fields.tokens} onChange={set("tokens")} placeholder="Tokens a day" inputMode="numeric" autoComplete="off" aria-invalid={Boolean(read.problem && fields.tokens.trim()) || undefined} disabled={busy} className="h-(--size-element-sm) w-28" />
    <Input aria-label={`Daily dollars for ${project.repository}`} value={fields.usd} onChange={set("usd")} placeholder="$ a day" inputMode="decimal" autoComplete="off" aria-invalid={Boolean(read.problem && fields.usd.trim()) || undefined} disabled={busy} className="h-(--size-element-sm) w-20" />
    <Button type="submit" size="sm" disabled={!changed || busy} aria-busy={saving || undefined} aria-label={`Save daily budget for ${project.repository}`}>
      {saving ? <LoaderCircle className="motion-safe:animate-spin-running" aria-hidden="true" /> : <Save aria-hidden="true" />}
      <span className="max-sm:sr-only">{saving ? "Saving" : "Save budget"}</span>
    </Button>
  </form>;
}
