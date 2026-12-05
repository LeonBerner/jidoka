import React from "react";
import { StatusBadge } from "@/components/ui/badge";
import { Code } from "@/components/ui/code";

// OnOff is a setting that is on or off: on in the done colours, off in the
// grey of something stopped on purpose, which needs no one.
export function OnOff({ on, labels = ["On", "Off"] }) {
  return <StatusBadge state={on ? "done" : "cancelled"}>{on ? labels[0] : labels[1]}</StatusBadge>;
}

// CodeList is a few identifiers from config.yaml, such as logins or
// repositories, that wrap as a row.
export function CodeList({ label, values }) {
  return <ul aria-label={label} className="flex min-w-0 flex-wrap gap-2">
    {values.map(value => <li key={value} className="min-w-0 break-words"><Code>{value}</Code></li>)}
  </ul>;
}

// CodeAnd joins identifiers in a sentence: A, B and C.
export function CodeAnd({ values }) {
  return values.map((value, index) => <React.Fragment key={value}>
    {index > 0 && (index === values.length - 1 ? " and " : ", ")}
    <Code>{value}</Code>
  </React.Fragment>);
}
