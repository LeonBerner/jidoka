import { Code } from "@/components/ui/code";
import { Notice } from "@/components/ui/notice";
import { FactoryFileStatus, type FactoryUpdate } from "@/gen/jidoka/v1/pipelines_pb";
import { factoryUpdateLine } from "./factory";

const notes: Partial<Record<FactoryFileStatus, string>> = {
  [FactoryFileStatus.EDITED]: "edited locally",
  [FactoryFileStatus.MISSING]: "missing",
};

// Jobs run while shipped factory files are out of date, so it is news a person
// acts on when they choose, not a stop.
export function FactoryNotice({ updates }: { updates: FactoryUpdate[] }) {
  return <Notice state="attention" data-factory-warning className="[&_code]:bg-transparent [&_code]:px-0 [&_code]:text-current">
    <p>{factoryUpdateLine(updates)} Run <Code>jidoka factory upgrade</Code>, then <Code>jidoka reload</Code>.</p>
    <ul className="m-0 mt-1 flex list-none flex-wrap gap-x-4 gap-y-1 p-0 text-sm">
      {updates.map(file => <li key={file.path}><Code>{file.path}</Code>{notes[file.status] && ` (${notes[file.status]})`}</li>)}
    </ul>
  </Notice>;
}
