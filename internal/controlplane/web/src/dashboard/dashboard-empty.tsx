import { Plus, RotateCcw } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Code } from "@/components/ui/code";
import { EmptyState } from "@/components/ui/empty-state";
import { ranges } from "../dashboard";

// DashboardEmpty is the whole dashboard with nothing to count. A workspace
// with no jobs yet gets the jobs figure and the action that starts one. A
// range or repository that matched nothing gets the way back to everything.
export function DashboardEmpty({ kind, repo, days, canRun, onReset }: { kind: "workspace" | "filtered"; repo: string; days: number; canRun: boolean; onReset: () => void }) {
  const filtered = kind === "filtered";
  const canReset = filtered && (Boolean(repo) || days < ranges[ranges.length - 1]);
  const title = filtered
    ? (repo ? "No jobs match these filters" : `No jobs in the last ${days} days`)
    : "No jobs yet";
  const description = filtered
    ? (repo
      ? <>No jobs ran for <Code>{repo}</Code> in the last {days} days.</>
      : <>No jobs ran in the last {days} days. Older jobs are still in <a href="#/jobs">Jobs</a>.</>)
    : (canRun
      ? "Start your first job to track merged pull requests, cycle time, model performance and spend here."
      : "Merged pull requests, cycle time, model performance and spend show up here once jobs run.");
  const action = canReset
    ? <Button onClick={onReset}><RotateCcw aria-hidden="true" />Reset filters</Button>
    : <>
      {canRun && <Button asChild variant="primary"><a href="#/new"><Plus aria-hidden="true" />New job</a></Button>}
      <Button asChild><a href="#/jobs">View jobs</a></Button>
    </>;
  return <EmptyState title={title} figure={filtered ? undefined : "jobs"} action={action}>
    <p>{description}</p>
  </EmptyState>;
}
