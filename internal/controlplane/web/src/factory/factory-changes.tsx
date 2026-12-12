import { useState } from "react";
import { useQuery } from "@connectrpc/connect-query";
import { FlaskConical, Layers, LoaderCircle } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Code } from "@/components/ui/code";
import { Dialog, DialogTrigger } from "@/components/ui/dialog";
import { ErrorBanner } from "@/components/ui/error-banner";
import { Notice } from "@/components/ui/notice";
import { Problem } from "@/components/ui/problem";
import { AgentService } from "@/gen/jidoka/v1/agents_pb";
import { AutomationService } from "@/gen/jidoka/v1/automations_pb";
import { UserRole } from "@/gen/jidoka/v1/identity_pb";
import { FactoryFileChangeKind, PipelineService, type FactoryFileChange, type GetFactoryChangesResponse, type ReloadResponse } from "@/gen/jidoka/v1/pipelines_pb";
import { RunEvalDialog } from "../evals/run-eval-dialog";
import { errorText, useWrite } from "../query";
import { sentence } from "../settings";
import { factoryFilesLine, showsFactoryChanges } from "./factory";
import { FactoryDiffDialog } from "./factory-diff-dialog";

// The banner names this many paths, and how many more the diff holds.
const shownPaths = 6;

const kindNotes: Partial<Record<FactoryFileChangeKind, string>> = {
  [FactoryFileChangeKind.ADDED]: "added",
  [FactoryFileChangeKind.REMOVED]: "removed",
};

// ChangedPaths names the files that differ, the first few of them.
function ChangedPaths({ files }: { files: FactoryFileChange[] }) {
  const more = files.length - shownPaths;
  return <ul aria-label="Changed files" className="m-0 flex list-none flex-wrap gap-x-4 gap-y-1 p-0 text-sm text-text-secondary">
    {files.slice(0, shownPaths).map(file => <li key={file.path} className="min-w-0 [overflow-wrap:anywhere]">
      <Code>{file.path}</Code>{kindNotes[file.kind] && ` (${kindNotes[file.kind]})`}
    </li>)}
    {more > 0 && <li>and {more} more</li>}
  </ul>;
}

// ReloadOutcome is what a reload applied, which takes the changes' place: each
// change, the settings that wait for a restart, and a warning about the
// factory. A reload applies config.yaml as well, so not every line is a file.
function ReloadOutcome({ outcome }: { outcome: ReloadResponse }) {
  const waits = outcome.restartNeeded.length > 0 || outcome.factoryWarning !== "";
  return <Notice state={waits ? "attention" : "done"} data-reload-outcome className="[&_code]:bg-transparent [&_code]:px-0 [&_code]:text-current">
    <p className="font-medium">{outcome.changed.length ? "Reloaded. Runs queued from now on use these changes:" : "Reloaded. Nothing had changed."}</p>
    {outcome.changed.length > 0 && <ul className="m-0 mt-1 flex list-none flex-col gap-1 p-0 text-sm">
      {outcome.changed.map(line => <li key={line}>{line}</li>)}
    </ul>}
    {outcome.restartNeeded.length > 0 && <p className="mt-1 text-sm">
      Restart the control plane to apply {outcome.restartNeeded.map((setting, index) => <span key={setting}>{index > 0 && ", "}<Code>{setting}</Code></span>)}.
    </p>}
    {outcome.factoryWarning && <p className="mt-1 text-sm">{sentence(outcome.factoryWarning)}</p>}
  </Notice>;
}

// ChangesBanner is the factory directory's changes, drawn as a draft: a dashed
// hairline and no hue, since nothing in it runs yet. Its buttons are View diff
// for anyone, then Run eval and Reload for an admin while the files load and
// one process holds the whole control plane. Run eval also needs a pipeline
// the changes touch, whose jobs it replays.
function ChangesBanner({ changes, admin, reloading, onReload }: { changes: GetFactoryChangesResponse; admin: boolean; reloading: boolean; onReload: () => void }) {
  const { files, problem, pipelines, restartToApply } = changes;
  const [evaluating, setEvaluating] = useState(false);
  const title = files.length ? factoryFilesLine(files.length) : "The factory directory doesn’t load";
  const acts = admin && !restartToApply;
  return <section data-factory-changes aria-label="Factory changes" className="flex min-w-0 flex-wrap items-start justify-between gap-x-4 gap-y-3 rounded-container border border-dashed border-border-strong bg-background-surface px-4 py-3">
    <div className="flex min-w-0 grow basis-80 items-start gap-2">
      <span className="flex h-5 shrink-0 items-center"><Layers className="size-(--size-icon-md) text-text-secondary" aria-hidden="true" /></span>
      <div className="flex min-w-0 grow flex-col gap-1">
        <p className="font-medium text-balance">{title}</p>
        {files.length > 0 && <ChangedPaths files={files} />}
        {problem && <Problem state="stopped">{files.length ? "These files don’t load, so they can’t be reloaded. " : ""}{sentence(problem)}</Problem>}
        {acts && !problem && !pipelines.length && <p className="text-sm text-text-secondary">These changes touch no pipeline, so an eval has no job to replay.</p>}
        {restartToApply && <Problem>This control plane runs as separate processes, and a reload would reach only one. Restart them to apply the changes.</Problem>}
      </div>
    </div>
    <div className="flex shrink-0 flex-wrap items-center gap-2">
      {files.length > 0 && <Dialog>
        <DialogTrigger asChild><Button size="sm">View diff</Button></DialogTrigger>
        <FactoryDiffDialog files={files} />
      </Dialog>}
      {acts && <Dialog open={evaluating} onOpenChange={setEvaluating}>
        <DialogTrigger asChild><Button size="sm" disabled={Boolean(problem) || !pipelines.length}><FlaskConical aria-hidden="true" />Run eval</Button></DialogTrigger>
        <RunEvalDialog pipelines={pipelines} onStarted={() => setEvaluating(false)} />
      </Dialog>}
      {acts && <Button size="sm" onClick={onReload} disabled={reloading || Boolean(problem)} aria-busy={reloading || undefined}>
        {reloading && <LoaderCircle className="motion-safe:animate-spin-running" aria-hidden="true" />}
        {reloading ? "Reloading" : "Reload"}
      </Button>}
    </div>
  </section>;
}

// FactoryChanges is the factory directory's edits that are not live yet, on
// each page of the Factory, and on a pipeline's page while they touch it. A
// reload refreshes every read of the factory, and says what it applied.
export function FactoryChanges({ role, pipeline }: { role: UserRole; pipeline?: string }) {
  const changes = useQuery(PipelineService.method.getFactoryChanges);
  const reload = useWrite(PipelineService.method.reload, { invalidates: [PipelineService, AgentService, AutomationService] });
  const [outcome, setOutcome] = useState<ReloadResponse>();
  const failure = errorText(reload.error);

  async function reloadNow() {
    setOutcome(undefined);
    setOutcome(await reload.mutateAsync({}).catch(() => undefined));
  }

  return <>
    {outcome && <ReloadOutcome outcome={outcome} />}
    {showsFactoryChanges(changes.data, pipeline) && <ChangesBanner changes={changes.data} admin={role === UserRole.ADMIN} reloading={reload.isPending} onReload={reloadNow} />}
    {failure && <ErrorBanner message={`Couldn’t reload. ${sentence(failure)}`} />}
  </>;
}
