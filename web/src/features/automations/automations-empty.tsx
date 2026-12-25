import { Plus } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Code, CodeBlock } from "@/components/ui/code";
import { EmptyState } from "@/components/ui/empty-state";
import { automationExample } from "./automation-example";
import { useHarnesses } from "@/shared/harnesses";

export function AutomationsEmpty({ canRun, onNew }: { canRun: boolean; onNew?: () => void }) {
  const harnesses = useHarnesses();
  return <EmptyState title="No automations yet" figure="automations" action={canRun && <Button variant="primary" onClick={onNew}>
    <Plus aria-hidden="true" />New automation
  </Button>}>
    <p>
      An automation is a saved prompt with a repository, a pipeline, an optional harness and model, and an optional cron schedule. Run one by hand or on its schedule. Every run appears in <a href="#/jobs">Jobs</a>.
    </p>
    <div className="flex flex-col gap-2">
      <span className="text-sm font-medium text-text-primary">You can also check in files under <Code>factory/automations/</Code></span>
      <CodeBlock>{automationExample(harnesses)}</CodeBlock>
    </div>
  </EmptyState>;
}
