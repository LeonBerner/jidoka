import { Banner } from "@/components/ui/banner";
import { Code } from "@/components/ui/code";
import { FactoryFileStatus, type FactoryUpdate } from "@/gen/jidoka/v1/pipelines_pb";
import { factoryUpdateLine } from "./pipelines";

const notes: Partial<Record<FactoryFileStatus, string>> = {
  [FactoryFileStatus.EDITED]: "edited locally",
  [FactoryFileStatus.MISSING]: "missing",
};

export function FactoryNotice({ updates }: { updates: FactoryUpdate[] }) {
  return <Banner title={factoryUpdateLine(updates)} data-factory-warning>
    <p>Run <Code>jidoka factory upgrade</Code>, then <Code>jidoka reload</Code>.</p>
    <ul className="m-0 flex list-none flex-wrap gap-x-4 gap-y-1 p-0 text-sm">
      {updates.map(file => <li key={file.path}><Code>{file.path}</Code>{notes[file.status] && ` (${notes[file.status]})`}</li>)}
    </ul>
  </Banner>;
}
