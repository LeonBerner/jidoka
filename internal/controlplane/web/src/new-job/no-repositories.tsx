import { Plus } from "lucide-react";
import { Button } from "@/components/ui/button";
import { EmptyState } from "@/components/ui/empty-state";

// NoRepositories stands in for the form when no repository is connected, since
// a job needs one to work on. An admin goes straight to Projects to connect
// one; anyone else is told who can.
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
