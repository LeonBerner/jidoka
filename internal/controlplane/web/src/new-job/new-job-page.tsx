import { ArrowLeft } from "lucide-react";
import { Button } from "@/components/ui/button";
import { ErrorBanner } from "@/components/ui/error-banner";
import { Notice } from "@/components/ui/notice";
import { TextLink } from "@/components/ui/text-link";
import { UserRole } from "@/gen/jidoka/v1/identity_pb";
import { hasOnlineRunner } from "../new-job";
import { NewJobForm } from "./new-job-form";
import { NewJobSkeleton } from "./new-job-skeleton";
import { NoRepositories } from "./no-repositories";
import { useRunOptions } from "./use-run-options";

// NewJobPage is where a person starts a job by hand: a repository, a
// pipeline and a prompt. It shows the form's shape while the choices load, the
// error with Retry when they fail, and the way to Projects when there is no
// repository to work on.
export function NewJobPage({ role = UserRole.ADMIN, onSignedOut }: { role?: UserRole; onSignedOut?: () => void }) {
  const { options, loadError, retrying, retry } = useRunOptions(onSignedOut);
  const form = options?.repositories.length ? options : null;
  const noRunners = form && form.runnersLoaded && !hasOnlineRunner(form.runners);

  return <div className="flex min-w-0 flex-col gap-6 px-4 pt-6 pb-12 md:px-8">
    <header className="flex flex-col items-start gap-2">
      <Button asChild variant="ghost" size="sm" className="-ml-2">
        <a href="#/jobs"><ArrowLeft aria-hidden="true" />Jobs</a>
      </Button>
      <h1 id="new-job-heading" className="text-lg font-semibold text-balance">New job</h1>
    </header>
    {!options && !loadError && <NewJobSkeleton />}
    {!options && loadError && <ErrorBanner className="max-w-(--size-form)" message={loadError} onRetry={retry} retrying={retrying} />}
    {options && !form && <NoRepositories isAdmin={role === UserRole.ADMIN} />}
    {noRunners && <Notice className="max-w-(--size-form)">
      No runners are online. You can still start a job, and it waits in the queue until a runner connects. <TextLink href="#/runners">View runners</TextLink>
    </Notice>}
    {form && <NewJobForm options={form} onSignedOut={onSignedOut} />}
  </div>;
}
