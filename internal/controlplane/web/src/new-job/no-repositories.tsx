import { Plus } from "lucide-react";
import { Button } from "@/components/ui/button";
import { EmptyState } from "@/components/ui/empty-state";

// An admin goes straight to Projects to connect a repository; anyone else is
// told who can.
export function NoRepositories({ isAdmin }: { isAdmin: boolean }) {
  return <EmptyState
    className="max-w-(--size-form)"
    title="No repositories connected"
    figure="repositories"
    action={isAdmin && <Button asChild variant="primary">
      <a href="#/settings/projects"><Plus aria-hidden="true" />Connect a repository</a>
    </Button>}
  >
    <p>
      {isAdmin
        ? "A job works on a repository. Connect one in Projects, then start the job here."
        : "A job works on a repository, and none is connected yet. Ask an admin to connect one in Projects."}
    </p>
  </EmptyState>;
}
