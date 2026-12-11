import { Zap } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Code } from "@/components/ui/code";
import { Description, DescriptionList } from "@/components/ui/description-list";
import type { Pipeline, PipelineTrigger } from "@/gen/jidoka/v1/pipelines_pb";
import { Section } from "../job/section";
import { pipelineInputs, type DeclaredInput } from "../new-job";
import { sortedEntries } from "./factory";

function InputLine({ input }: { input: DeclaredInput }) {
  return <li className="flex flex-wrap items-center gap-x-2 gap-y-1">
    <Code>{input.name}</Code>
    {input.required
      ? <Badge>Required</Badge>
      : <span className="text-text-secondary">{input.default === "" ? "Optional" : <>Default <Code>{input.default}</Code></>}</span>}
    {input.description && <span className="text-text-secondary">{input.description}</span>}
  </li>;
}

function MergeLine({ spec }: { spec: PipelineTrigger }) {
  return <li className="flex flex-wrap items-center gap-x-2 gap-y-1">
    <Zap className="size-(--size-icon-sm) text-text-secondary" aria-hidden="true" />
    <Code>{spec.pipeline}</Code>
    {sortedEntries(spec.inputs).map(([name, value]) => <Code key={name}>{name}={value}</Code>)}
  </li>;
}

const list = "m-0 flex list-none flex-col gap-2 p-0";

// PipelineMeta is what else a pipeline's file says: the labels a runner needs,
// the inputs a job gives it, and the pipelines a merge starts. A pipeline
// that says none of it has no section.
export function PipelineMeta({ pipeline }: { pipeline: Pipeline }) {
  const { runsOn, onMerge } = pipeline;
  const inputs = pipelineInputs(pipeline);
  if (!runsOn.length && !inputs.length && !onMerge.length) return null;
  return <Section title="Details">
    <DescriptionList label={`Details of ${pipeline.name}`} layout="rows">
      {runsOn.length > 0 && <Description term="Runs on"><span className="flex flex-wrap gap-1">{runsOn.map(label => <Badge key={label} className="font-mono">{label}</Badge>)}</span></Description>}
      {inputs.length > 0 && <Description term="Inputs"><ul className={list}>{inputs.map(input => <InputLine key={input.name} input={input} />)}</ul></Description>}
      {onMerge.length > 0 && <Description term="On merge"><ul className={list}>{onMerge.map((spec, index) => <MergeLine key={`${spec.pipeline}-${index}`} spec={spec} />)}</ul></Description>}
    </DescriptionList>
  </Section>;
}
