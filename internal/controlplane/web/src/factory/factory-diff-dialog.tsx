import { Badge } from "@/components/ui/badge";
import { Code, CodeBlock } from "@/components/ui/code";
import { DialogContent } from "@/components/ui/dialog";
import { FactoryFileChangeKind, type FactoryFileChange } from "@/gen/jidoka/v1/pipelines_pb";
import { cn, focusRing } from "@/lib/utils";
import { factoryFilesLine } from "./factory";

const kindWords: Record<FactoryFileChangeKind, string> = {
  [FactoryFileChangeKind.UNSPECIFIED]: "Changed",
  [FactoryFileChangeKind.ADDED]: "Added",
  [FactoryFileChangeKind.REMOVED]: "Removed",
  [FactoryFileChangeKind.CHANGED]: "Changed",
};

// FileDiff is one file's diff from the live factory, in mono like a run's
// patch, or why there is none to show.
function FileDiff({ file }: { file: FactoryFileChange }) {
  if (file.tooLarge) return <p className="text-sm text-text-secondary">This diff is too large to show here. Compare the file in the factory directory.</p>;
  if (!file.diff) return <p className="text-sm text-text-secondary">The file is empty.</p>;
  return <CodeBlock tabIndex={0} aria-label={`Diff of ${file.path}`} className={cn("max-h-96", focusRing)}>{file.diff}</CodeBlock>;
}

// FactoryDiffDialog is every file of the factory directory that differs from
// the live factory, each with what was done to it and its diff.
export function FactoryDiffDialog({ files }: { files: FactoryFileChange[] }) {
  return <DialogContent title="Factory changes" description={factoryFilesLine(files.length)} className="max-w-(--size-form)" data-factory-diff>
    <div className="flex flex-col gap-6">
      {files.map(file => <section key={file.path} data-factory-file={file.path} className="flex min-w-0 flex-col gap-2">
        <h3 className="flex min-w-0 flex-wrap items-center gap-2">
          <Code className="min-w-0 [overflow-wrap:anywhere]">factory/{file.path}</Code>
          <Badge>{kindWords[file.kind]}</Badge>
        </h3>
        <FileDiff file={file} />
      </section>)}
    </div>
  </DialogContent>;
}
