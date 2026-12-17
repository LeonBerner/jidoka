import { Fragment } from "react";
import { StatusBadge } from "@/components/ui/badge";
import { Code } from "@/components/ui/code";

// Off takes the grey of something stopped on purpose, which needs no one.
export function OnOff({ on, labels = ["On", "Off"] }: { on: boolean; labels?: [string, string] }) {
  return <StatusBadge state={on ? "done" : "cancelled"}>{on ? labels[0] : labels[1]}</StatusBadge>;
}

export function CodeList({ label, values }: { label: string; values: string[] }) {
  return <ul aria-label={label} className="flex min-w-0 flex-wrap gap-2">
    {values.map(value => <li key={value} className="min-w-0 break-words"><Code>{value}</Code></li>)}
  </ul>;
}

// "A, B and C".
export function CodeAnd({ values }: { values: string[] }) {
  return values.map((value, index) => <Fragment key={value}>
    {index > 0 && (index === values.length - 1 ? " and " : ", ")}
    <Code>{value}</Code>
  </Fragment>);
}
