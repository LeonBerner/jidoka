import { useState } from "react";
import { LoaderCircle, RotateCcw } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogClose, DialogContent, DialogTrigger } from "@/components/ui/dialog";
import { ErrorBanner } from "@/components/ui/error-banner";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { JobService, type Job, type OverBudget } from "@/gen/jidoka/v1/jobs_pb";
import { errorText, useWrite } from "@/api/query";
import { sentence } from "@/shared/sentence";
import { dailyLine, isDaily, overBudgetLine, raisedBudget, toBudget } from "@/shared/budget";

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
