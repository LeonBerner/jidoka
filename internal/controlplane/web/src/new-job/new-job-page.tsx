import { ArrowLeft } from "lucide-react";
import { useQuery } from "@connectrpc/connect-query";
import { Button } from "@/components/ui/button";
import { ErrorBanner } from "@/components/ui/error-banner";
import { Notice } from "@/components/ui/notice";
import { TextLink } from "@/components/ui/text-link";
import { UserRole } from "@/gen/jidoka/v1/identity_pb";
import { JobService } from "@/gen/jidoka/v1/jobs_pb";
import { draftFrom, draftOn, hasOnlineRunner } from "../new-job";
import { errorText, useRetry } from "../query";
import { jobHref } from "../routes";
import { NewJobForm } from "./new-job-form";
import { NewJobSkeleton } from "./new-job-skeleton";
import { NoRepositories } from "./no-repositories";
import { useRunOptions } from "./use-run-options";

// NewJobPage is where a person starts a job by hand: a repository, a
// pipeline and a prompt. It shows the form's shape while the choices load, the
// error with Retry when they fail, and the way to Projects when there is no
// repository to work on. Given the job to start from, it opens filled from
// that job, once the job has loaded; a job that fails to load leaves the form
// empty and says so. Given a pipeline instead, it opens on that pipeline.
export function NewJobPage({ role = UserRole.ADMIN, from = "", pipeline = "" }: { role?: UserRole; from?: string; pipeline?: string }) {
  const { options, loadError, retrying, retry } = useRunOptions();
  const source = useQuery(JobService.method.getJob, { jobId: from }, { enabled: Boolean(from) });
  const sourceRetry = useRetry(source.refetch);
  const sourceError = from ? errorText(source.error) : "";
  const filling = Boolean(from) && !source.data && !sourceError;
  const form = options?.repositories.length ? options : null;
  const noRunners = form && form.runnersLoaded && !hasOnlineRunner(form.runners);

  return <div className="flex min-w-0 flex-col gap-6 px-4 pt-6 pb-12 md:px-8">
    <header className="flex flex-col items-start gap-2">
      <Button asChild variant="ghost" size="sm" className="-ml-2">
        <a href="#/jobs"><ArrowLeft aria-hidden="true" />Jobs</a>
      </Button>
      <h1 id="new-job-heading" className="text-lg font-medium text-balance">New job</h1>
      {from && <p data-new-job-from className="text-sm text-text-secondary">Filled from <TextLink href={jobHref(from)} className="font-mono">{from}</TextLink></p>}
    </header>
    {(!options || filling) && !loadError && <NewJobSkeleton />}
    {!options && loadError && <ErrorBanner className="max-w-(--size-form)" message={loadError} onRetry={retry} retrying={retrying} />}
    {sourceError && <ErrorBanner className="max-w-(--size-form)" message={`Couldn’t fill the form from ${from}: ${sourceError}`} onRetry={sourceRetry.retry} retrying={sourceRetry.retrying} />}
    {options && !form && <NoRepositories isAdmin={role === UserRole.ADMIN} />}
    {noRunners && <Notice className="max-w-(--size-form)">
      No runners are online. You can still start a job, and it waits in the queue until a runner connects. <TextLink href="#/runners">View runners</TextLink>
    </Notice>}
    {form && !filling && <NewJobForm key={source.data ? "filled" : "empty"} options={form} fields={source.data ? draftFrom(source.data) : pipeline ? draftOn(pipeline) : undefined} />}
  </div>;
}
