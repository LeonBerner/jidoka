import React from "react";
import { Code } from "@/components/ui/code";
import { Description, DescriptionList } from "@/components/ui/description-list";
import { Problem } from "@/components/ui/problem";
import type { RunRoute } from "@/gen/jidoka/v1/jobs_pb";

// List is a few things of one kind, one to a line, or none.
function List({ items }: { items: React.ReactNode[] }) {
  if (!items.length) return <p className="text-text-secondary">None</p>;
  return <ul className="flex min-w-0 flex-col gap-1">{items.map((item, index) => <li key={index} className="min-w-0">{item}</li>)}</ul>;
}

// Route is how a run's agent said it did its work: the playbook it followed
// and why, the principles that changed a decision, and the checks it ran. It
// is the run's, so it says so, and every agent step of the run shows the same
// one. A route.json that is not valid says why.
export function Route({ route, run }: { route: RunRoute; run: string }) {
  return <div data-route className="flex min-w-0 max-w-(--size-prose) flex-col gap-3">
    <p className="text-sm text-pretty text-text-secondary">
      {run} left this route in <Code>route.json</Code>: the playbook its agent followed, the principles that changed a decision and the checks it ran. It is the run’s, so each of its agent steps shows it.
    </p>
    {route.invalid
      ? <Problem>route.json is not valid, so this run cannot say which playbook its agent followed: {route.invalid}</Problem>
      : <DescriptionList label={`Route of ${run.toLowerCase()}`} layout="rows">
        <Description term="Playbook">
          <p className="font-medium">{route.playbookTitle || route.playbook}</p>
          <p className="text-pretty text-text-secondary">{route.reason}</p>
        </Description>
        <Description term="Principles">
          <List items={route.principles.map(principle => principle.title || principle.name)} />
        </Description>
        <Description term="Checks">
          <List items={route.checks.map(check => <Code className="[overflow-wrap:anywhere]">{check}</Code>)} />
        </Description>
      </DescriptionList>}
  </div>;
}
