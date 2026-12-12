import { Fragment, useState, type FormEvent } from "react";
import { FlaskConical, LoaderCircle } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Code } from "@/components/ui/code";
import { DialogClose, DialogContent } from "@/components/ui/dialog";
import { ErrorBanner } from "@/components/ui/error-banner";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Notice } from "@/components/ui/notice";
import { EvalService } from "@/gen/jidoka/v1/evals_pb";
import { errorText, useWrite } from "../query";
import { evalHref } from "../routes";
import { sentence } from "../settings";

const formId = "run-eval-form";

// An eval replays 20 jobs unless asked for another count, enough for a median
// without much spend. The control plane replays at most 100.
const defaultReplays = 20;
const maxReplays = 100;

// Pipelines names the pipelines an eval replays, as a list in a sentence.
function Pipelines({ names }: { names: string[] }) {
  return names.map((name, index) => <Fragment key={name}>
    {index > 0 && (index === names.length - 1 ? " and " : ", ")}
    <Code>{name}</Code>
  </Fragment>);
}

// RunEvalDialog starts an eval of the factory directory's changes. The
// control plane picks the newest jobs that finished on the pipelines the
// changes touch, as many as asked, and the page then opens on the eval.
export function RunEvalDialog({ pipelines, onStarted }: { pipelines: string[]; onStarted: () => void }) {
  const [count, setCount] = useState(String(defaultReplays));
  const start = useWrite(EvalService.method.startEval);
  const asked = Number(count);
  const valid = Number.isInteger(asked) && asked >= 1 && asked <= maxReplays;
  const failure = errorText(start.error);

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (!valid || start.isPending) return;
    const started = await start.mutateAsync({ candidateOnDisk: true, count: asked }).catch(() => undefined);
    if (!started) return;
    onStarted();
    window.location.hash = evalHref(started.eval);
  }

  return <DialogContent
    title="Run eval"
    description="Replay past jobs with the factory directory’s changes, and compare what each replay does with what its job did on the live factory"
    data-run-eval
    footer={<>
      <DialogClose asChild><Button disabled={start.isPending}>Cancel</Button></DialogClose>
      <Button type="submit" form={formId} variant="primary" disabled={!valid || start.isPending} aria-busy={start.isPending || undefined}>
        {start.isPending ? <LoaderCircle className="motion-safe:animate-spin-running" aria-hidden="true" /> : <FlaskConical aria-hidden="true" />}
        {start.isPending ? "Starting" : "Start eval"}
      </Button>
    </>}
  >
    <form id={formId} onSubmit={submit} className="flex flex-col gap-4">
      <p className="text-pretty">It replays the newest jobs that finished on <Pipelines names={pipelines} />, the pipelines these changes touch.</p>
      <Field label="Jobs to replay" hint={`From 1 to ${maxReplays}. Fewer when fewer have finished.`} error={valid ? undefined : `Choose from 1 to ${maxReplays} jobs`}>
        <Input type="number" inputMode="numeric" min={1} max={maxReplays} value={count} onChange={event => setCount(event.target.value)} className="w-24" />
      </Field>
      <Notice state="attention">Each replay opens a real pull request on its repository. Jidoka closes it once the replay ends, never merges it, starts no linked job and tells no tracker.</Notice>
      {failure && <ErrorBanner message={`Couldn’t start the eval. ${sentence(failure)}`} />}
    </form>
  </DialogContent>;
}
