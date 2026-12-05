import React from "react";
import { Banner } from "@/components/ui/banner";
import { Code } from "@/components/ui/code";
import { factoryUpdateLine } from "../../settings.js";

const notes = { edited: "edited locally", missing: "missing" };

// FactoryNotice says that files the factory shipped with are out of date, which
// ones, and the two commands that bring them up to date.
export function FactoryNotice({ updates }) {
  return <Banner title={factoryUpdateLine(updates)} data-factory-warning>
    <p>Run <Code>jidoka factory upgrade</Code>, then <Code>jidoka reload</Code>.</p>
    <ul className="m-0 flex list-none flex-wrap gap-x-4 gap-y-1 p-0 text-sm">
      {updates.map(file => <li key={file.path}><Code>{file.path}</Code>{notes[file.status] && ` (${notes[file.status]})`}</li>)}
    </ul>
  </Banner>;
}
