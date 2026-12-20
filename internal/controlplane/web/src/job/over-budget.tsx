import { useState } from "react";
import { LoaderCircle, RotateCcw } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogClose, DialogContent, DialogTrigger } from "@/components/ui/dialog";
import { ErrorBanner } from "@/components/ui/error-banner";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { PanelSection } from "@/components/ui/panel";
import { StatusIcon } from "@/components/ui/status-icon";
import { JobService, type Budget, type Job, type OverBudget } from "@/gen/jidoka/v1/jobs_pb";
import { toBudget } from "../budget";
import { errorText, useWrite } from "../query";
import { sentence } from "../settings";
import { formatUSD } from "../stats";

// An amount as the job's log words it: "$2.50", "850k tokens", "2.1M tokens".
export function budgetAmount(unit: string, amount: number): string {
  if (unit === "usd") return formatUSD(amount);
  const short = (value: number) => String(Math.round(value * 10) / 10);
  if (amount < 1000) return `${short(amount)} tokens`;
  if (amount < 1_000_000) return `${short(amount / 1000)}k tokens`;
  return `${short(amount / 1_000_000)}M tokens`;
}

// isDaily says the cap is a project's or an automation's daily budget, which a
// higher budget for the job does not raise.
export function isDaily(over: OverBudget): boolean {
  return over.scope === "project" || over.scope === "automation";
}

// overBudgetLine says what was spent against which cap.
export function overBudgetLine(over: OverBudget): string {
  const spent = budgetAmount(over.unit, over.spent);
  const limit = budgetAmount(over.unit, over.limit);
  if (isDaily(over)) return `The ${over.scope} has spent ${spent} of its daily ${limit} today (UTC), so the run did not start.`;
  if (!over.step) return `The job has spent ${spent} of its ${limit}, so the run did not start.`;
  return `${over.step} spent ${spent} of ${over.scope === "step" ? "its own" : "the job's"} ${limit}.`;
}

// A raised budget keeps what the job's budget already set, with the unit it
// went over at twice the cap.
export function raisedBudget(over: OverBudget, budget?: Budget): { tokens: string; usd: string } {
  const raised = { tokens: budget?.tokens === undefined ? "" : String(budget.tokens), usd: budget?.usd === undefined ? "" : String(budget.usd) };
  if (over.limit <= 0) return raised;
  if (over.unit === "tokens") raised.tokens = String(Math.ceil(over.limit * 2));
  if (over.unit === "usd") raised.usd = (Math.ceil(over.limit * 200) / 100).toFixed(2);
  return raised;
}

// The dialog runs the job again from the step that went over, when its run
// saved a workspace there, or else from the start.
function RaiseBudgetDialog({ job, over, fromStep, onStarted }: { job: Job; over: OverBudget; fromStep: string; onStarted: () => void }) {
  const rerun = useWrite(JobService.method.rerunJob);
  const prefill = raisedBudget(over, job.budget);
  const [tokens, setTokens] = useState(prefill.tokens);
  const [usd, setUsd] = useState(prefill.usd);
  const [problem, setProblem] = useState("");
  const failure = errorText(rerun.error);

  async function confirm() {
    if (rerun.isPending) return;
    const read = toBudget(tokens, usd);
    setProblem(read.problem ?? "");
    if (!read.budget) return;
    if (await rerun.mutateAsync({ jobId: job.id, fromStep, budget: read.budget }).catch(() => undefined)) onStarted();
  }

  return <DialogContent
    title="Run again with a higher budget"
    description={fromStep ? `The job carries on from ${fromStep} in the workspace its run saved, and may spend this much from now on` : "The job runs again from the start, and may spend this much from now on"}
    data-raise-budget-dialog
    footer={<>
      <DialogClose asChild><Button disabled={rerun.isPending}>Cancel</Button></DialogClose>
      <Button variant="primary" onClick={confirm} disabled={rerun.isPending} aria-busy={rerun.isPending || undefined}>
        {rerun.isPending ? <LoaderCircle className="motion-safe:animate-spin-running" aria-hidden="true" /> : <RotateCcw aria-hidden="true" />}
        {rerun.isPending ? "Starting" : "Run again"}
      </Button>
    </>}
  >
    <div className="flex flex-col gap-4">
      <p className="text-sm text-pretty text-text-primary">{overBudgetLine(over)}</p>
      <div className="flex flex-wrap gap-4">
        <Field label="Tokens" optional>
          <Input type="number" inputMode="numeric" min={0} step={1} value={tokens} onChange={event => setTokens(event.target.value)} className="w-40" data-budget-tokens />
        </Field>
        <Field label="Dollars" optional>
          <Input type="number" inputMode="decimal" min={0} step={0.01} value={usd} onChange={event => setUsd(event.target.value)} className="w-32" data-budget-usd />
        </Field>
      </div>
      {over.scope === "step" && <p className="text-sm text-pretty text-text-secondary">
        {over.step}’s own budget comes from the pipeline, so this does not raise it. Change it there, or run again from the step after it.
      </p>}
      {problem && <ErrorBanner message={problem} />}
      {failure && <ErrorBanner message={`Couldn’t run the job again. ${sentence(failure)}`} />}
    </div>
  </DialogContent>;
}

// dailyLine says how a job stopped by a daily budget can run.
export function dailyLine(over: OverBudget): string {
  return over.scope === "project"
    ? "Run it again tomorrow, or once an admin raises the project’s daily budget in Settings."
    : "Run it again tomorrow, or once someone raises the automation’s daily budget.";
}

// A daily budget is raised where it is set, not on the job. So a job that it
// stopped gets a line that says so in place of the button.
export function RaiseBudgetButton({ job, over, fromStep = "", primary = false }: { job: Job; over: OverBudget; fromStep?: string; primary?: boolean }) {
  const [open, setOpen] = useState(false);
  if (isDaily(over)) return <p className="text-sm text-pretty text-text-secondary" data-daily-budget>{dailyLine(over)}</p>;
  return <Dialog open={open} onOpenChange={setOpen}>
    <DialogTrigger asChild>
      <Button size="sm" variant={primary ? "primary" : "secondary"} data-raise-budget>
        <RotateCcw aria-hidden="true" />Run again with a higher budget
      </Button>
    </DialogTrigger>
    {open && <RaiseBudgetDialog job={job} over={over} fromStep={fromStep} onStarted={() => setOpen(false)} />}
  </Dialog>;
}

// canRun says that the person may run jobs. fromStep is the step the job may
// carry on from, or empty to run it from the start.
export function OverBudgetPanel({ job, over, canRun, fromStep }: { job: Job; over: OverBudget; canRun: boolean; fromStep: string }) {
  return <section data-over-budget aria-labelledby="over-budget" className="min-w-0 rounded-container border border-(--status-attention) bg-background-surface shadow-(--shadow-low)">
    <header className="flex min-h-(--size-row-default) flex-wrap items-center gap-2 border-b border-border-subtle bg-(--status-attention-tint) px-4 py-2">
      <StatusIcon state="attention" />
      <h2 id="over-budget" className="text-md font-medium text-(--status-attention-fg)">Over budget</h2>
    </header>
    <PanelSection>
      <p className="max-w-(--size-prose) text-base text-pretty text-text-primary">
        {overBudgetLine(over)} The job stopped there and does not retry by itself.
      </p>
      {canRun && <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
        <RaiseBudgetButton job={job} over={over} fromStep={fromStep} primary />
      </div>}
    </PanelSection>
  </section>;
}
