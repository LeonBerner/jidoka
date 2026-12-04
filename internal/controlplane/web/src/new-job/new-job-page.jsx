import { ArrowLeft } from "lucide-react";
import { Button } from "@/components/ui/button";
import { ErrorBanner } from "@/components/ui/error-banner";
import { Notice } from "@/components/ui/notice";
import { TextLink } from "@/components/ui/text-link";
import { hasOnlineRunner } from "../new-job.js";
import { NewJobForm } from "./new-job-form.jsx";
import { NewJobSkeleton } from "./new-job-skeleton.jsx";
import { NoRepositories } from "./no-repositories.jsx";
import { useRunOptions } from "./use-run-options.js";

// NewJobPage is where a person starts a job by hand: a repository, a
// pipeline and a prompt. It shows the form's shape while the choices load, the
// error with Retry when they fail, and the way to Projects when there is no
// repository to work on.
export function NewJobPage({ role = "admin", onSignedOut }) {
  const { options, loadError, retrying, retry } = useRunOptions(onSignedOut);
  const hasRepos = Boolean(options?.repositories.length);
  const noRunners = hasRepos && options.runnersLoaded && !hasOnlineRunner(options.runners);

  return <div className="flex min-w-0 flex-col gap-6 px-4 pt-6 pb-12 md:px-8">
    <header className="flex flex-col items-start gap-2">
      <Button asChild variant="ghost" size="sm" className="-ml-2">
        <a href="#/jobs"><ArrowLeft aria-hidden="true" />Jobs</a>
      </Button>
      <h1 id="new-job-heading" className="text-lg font-semibold text-balance">New job</h1>
    </header>
    {!options && !loadError && <NewJobSkeleton />}
    {!options && loadError && <ErrorBanner className="max-w-(--size-form)" message={loadError} onRetry={retry} retrying={retrying} />}
    {options && !hasRepos && <NoRepositories isAdmin={role === "admin"} />}
    {noRunners && <Notice className="max-w-(--size-form)">
      No runners are online. You can still start a job, and it waits in the queue until a runner connects. <TextLink href="#/runners">View runners</TextLink>
    </Notice>}
    {hasRepos && <NewJobForm options={options} onSignedOut={onSignedOut} />}
  </div>;
}
