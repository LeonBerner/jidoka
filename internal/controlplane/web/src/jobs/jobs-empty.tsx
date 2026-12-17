import { Plus } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Code } from "@/components/ui/code";
import { EmptyState } from "@/components/ui/empty-state";

export function JobsEmpty({ canRun, seesAll }: { canRun: boolean; seesAll: boolean }) {
  return <EmptyState title="No jobs yet" figure="jobs" action={canRun && <Button asChild variant="primary">
    <a href="#/new"><Plus aria-hidden="true" />New job</a>
  </Button>}>
    <p>
      {canRun
        ? <>Start one from a prompt with New job, run one on a schedule from <a href="#/automations">Automations</a>, or send one with <Code>POST /jidoka/run</Code>.</>
        : <>Jobs started from the web app, <a href="#/automations">Automations</a>, trackers or <Code>POST /jidoka/run</Code> show up here.</>}
    </p>
    {!seesAll && <p>You see only jobs of repositories your own forge account may read. An admin can link yours in Settings → Team.</p>}
  </EmptyState>;
}

export function NoMatches({ filtered, onClear }: { filtered: boolean; onClear: () => void }) {
  return <EmptyState title="No jobs in this view" action={<Button onClick={onClear}>{filtered ? "Clear filters" : "Show all jobs"}</Button>}>
    <p>{filtered ? "The filters above hide every job in it." : "Jobs show up here as soon as one fits it."}</p>
  </EmptyState>;
}
