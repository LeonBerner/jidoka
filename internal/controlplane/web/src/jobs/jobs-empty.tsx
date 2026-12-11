import { Plus } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Code } from "@/components/ui/code";
import { EmptyState } from "@/components/ui/empty-state";

// JobsEmpty is the screen before the first job: where jobs come from, and the
// one action that starts one, for anyone who may.
export function JobsEmpty({ canRun }: { canRun: boolean }) {
  return <EmptyState title="No jobs yet" figure="jobs" action={canRun && <Button asChild variant="primary">
    <a href="#/new"><Plus aria-hidden="true" />New job</a>
  </Button>}>
    <p>
      {canRun
        ? <>Start one from a prompt with New job, run one on a schedule from <a href="#/automations">Automations</a>, or send one with <Code>POST /jidoka/run</Code>.</>
        : <>Jobs started from the web app, <a href="#/automations">Automations</a>, trackers or <Code>POST /jidoka/run</Code> show up here.</>}
    </p>
  </EmptyState>;
}

// NoMatches is a view with nothing in it, and the way back to every job: the
// filters cleared, or else the view All.
export function NoMatches({ filtered, onClear }: { filtered: boolean; onClear: () => void }) {
  return <EmptyState title="No jobs in this view" action={<Button onClick={onClear}>{filtered ? "Clear filters" : "Show all jobs"}</Button>}>
    <p>{filtered ? "The filters above hide every job in it." : "Jobs show up here as soon as one fits it."}</p>
  </EmptyState>;
}
