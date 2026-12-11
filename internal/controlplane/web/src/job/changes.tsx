import React from "react";
import { useQuery } from "@connectrpc/connect-query";
import { Download } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Code, CodeBlock } from "@/components/ui/code";
import { ErrorBanner } from "@/components/ui/error-banner";
import { TextLink } from "@/components/ui/text-link";
import type { PullRequest, Run } from "@/gen/jidoka/v1/jobs_pb";
import { RunService } from "@/gen/jidoka/v1/runs_pb";
import { cn, focusRing } from "@/lib/utils";
import { errorText, useRetry } from "../query";
import { LogSkeleton } from "./step";

// savePatch hands the browser the patch as a file to save.
function savePatch(patch: Uint8Array, fileName: string) {
  const url = URL.createObjectURL(new Blob([patch.slice()], { type: "text/x-patch" }));
  const link = document.createElement("a");
  link.href = url;
  link.download = fileName;
  document.body.append(link);
  link.click();
  link.remove();
  URL.revokeObjectURL(url);
}

// patchStat counts what a patch changes: the files, and the lines its hunks
// add and remove. The signature git format-patch ends with is not a line of
// the change.
export function patchStat(patch: string): { files: number; added: number; removed: number } {
  const stat = { files: 0, added: 0, removed: 0 };
  let inHunk = false;
  for (const line of patch.split("\n")) {
    if (line.startsWith("diff --git ")) {
      stat.files += 1;
      inHunk = false;
    } else if (line.startsWith("@@")) inHunk = true;
    else if (line === "-- ") inHunk = false;
    else if (inHunk && line.startsWith("+")) stat.added += 1;
    else if (inHunk && line.startsWith("-")) stat.removed += 1;
  }
  return stat;
}

// Patch is the change a run kept because it could not push it: what it
// changes, the patch itself, and a way to save it for git am. It is read when
// the tab first shows it, and kept, since a run's patch never changes.
function Patch({ runId }: { runId: string }) {
  const answer = useQuery(RunService.method.getRunPatch, { runId }, { staleTime: Infinity });
  const { retry, retrying } = useRetry(answer.refetch);
  const saved = answer.data;
  if (!saved) {
    const error = errorText(answer.error);
    return error ? <ErrorBanner message={error} onRetry={retry} retrying={retrying} /> : <LogSkeleton label="Loading the change" />;
  }
  const text = new TextDecoder().decode(saved.patch);
  const { files, added, removed } = patchStat(text);
  return <div className="flex min-w-0 flex-col gap-3">
    <div className="flex min-w-0 flex-wrap items-center gap-x-4 gap-y-2 text-sm text-text-secondary">
      <p data-patch-stat className="flex gap-2 tabular-nums">
        <span className="text-text-primary">{files === 1 ? "1 file" : `${files} files`}</span>
        <span>+{added}</span>
        <span>−{removed}</span>
      </p>
      <p className="min-w-0 text-pretty">This run couldn’t push its work. Apply it with <Code>git am</Code>.</p>
      <Button variant="secondary" size="sm" className="sm:ml-auto" onClick={() => savePatch(saved.patch, saved.fileName)}>
        <Download aria-hidden="true" />Download the change as a patch
      </Button>
    </div>
    <CodeBlock data-patch tabIndex={0} aria-label="The change as a patch" className={cn("max-h-[70vh] text-sm", focusRing)}>{text}</CodeBlock>
  </div>;
}

// Changes is what a run changed, as far as Jidoka keeps it: the patch of a
// run that could not push, or else where its pushed work is.
export function Changes({ run, pullRequest }: { run: Run; pullRequest?: PullRequest }) {
  if (run.hasPatch) return <Patch runId={run.id} />;
  return <p data-changes-none className="max-w-(--size-prose) text-sm text-pretty text-text-secondary">
    A run’s change shows here when it couldn’t push it.{" "}
    {pullRequest?.url ? <>What this job pushed is in <TextLink href={pullRequest.url} external>pull request #{pullRequest.number}</TextLink>.</> : "This run kept none."}
  </p>;
}
