import React from "react";
import { Zap } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Code } from "@/components/ui/code";
import { Description, DescriptionList } from "@/components/ui/description-list";
import { pipelineInputs } from "../../new-job.js";
import { sortedEntries } from "../../settings.js";

function InputLine({ input }) {
  return <li className="flex flex-wrap items-center gap-x-2 gap-y-1">
    <Code>{input.name}</Code>
    {input.required
      ? <Badge>Required</Badge>
      : <span className="text-text-secondary">{input.default === "" ? "Optional" : <>Default <Code>{input.default}</Code></>}</span>}
    {input.description && <span className="text-text-secondary">{input.description}</span>}
  </li>;
}

function MergeLine({ spec }) {
  return <li className="flex flex-wrap items-center gap-x-2 gap-y-1">
    <Zap className="size-(--size-icon-sm) text-text-secondary" aria-hidden="true" />
    <Code>{spec.pipeline}</Code>
    {sortedEntries(spec.vars).map(([name, value]) => <Code key={name}>{name}={value}</Code>)}
  </li>;
}

const list = "m-0 flex list-none flex-col gap-2 p-0";

// PipelineMeta is what a pipeline asks for and does around its steps: the
// runner labels it needs, the inputs a run takes and the pipelines it starts
// when it merges. It draws nothing for a pipeline that has none.
export function PipelineMeta({ pipeline }) {
  const runsOn = pipeline.runs_on || [];
  const inputs = pipelineInputs(pipeline);
  const onMerge = pipeline.on_merge || [];
  if (!runsOn.length && !inputs.length && !onMerge.length) return null;
  return <DescriptionList label={`Details of ${pipeline.name}`} layout="rows" className="px-4">
    {runsOn.length > 0 && <Description term="Runs on"><span className="flex flex-wrap gap-1">{runsOn.map(label => <Badge key={label} className="font-mono">{label}</Badge>)}</span></Description>}
    {inputs.length > 0 && <Description term="Inputs"><ul className={list}>{inputs.map(input => <InputLine key={input.name} input={input} />)}</ul></Description>}
    {onMerge.length > 0 && <Description term="On merge"><ul className={list}>{onMerge.map((spec, index) => <MergeLine key={`${spec.pipeline}-${index}`} spec={spec} />)}</ul></Description>}
  </DescriptionList>;
}
