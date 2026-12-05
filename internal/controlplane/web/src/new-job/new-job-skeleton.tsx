import type { ReactNode } from "react";
import { Skeleton } from "@/components/ui/skeleton";

function FieldSkeleton({ label, children }: { label: string; children?: ReactNode }) {
  return <div className="flex min-w-0 flex-col gap-1">
    <Skeleton className={`h-4 ${label}`} />
    {children ?? <Skeleton shape="control" />}
  </div>;
}

// NewJobSkeleton holds the form's place while its choices load, in the form's
// own shape: repository and branch, pipeline and what it runs, the prompt,
// the overrides, then Start job.
export function NewJobSkeleton() {
  return <div data-new-job-skeleton role="status" aria-busy="true" className="flex w-full max-w-(--size-form) flex-col gap-6">
    <span className="sr-only">Loading pipelines</span>
    <div className="flex flex-col gap-6" aria-hidden="true">
      <div className="grid gap-3 sm:grid-cols-2">
        <FieldSkeleton label="w-20" />
        <FieldSkeleton label="w-28" />
      </div>
      <div className="flex flex-col gap-2">
        <FieldSkeleton label="w-14" />
        <div className="flex flex-col gap-3 rounded-container border border-border-subtle bg-background-surface px-4 py-3">
          <Skeleton className="w-3/5" />
          <Skeleton className="w-2/5" />
        </div>
      </div>
      <FieldSkeleton label="w-14">
        <Skeleton data-prompt-skeleton className="h-44 w-full" />
      </FieldSkeleton>
      <div className="grid gap-3 sm:grid-cols-2">
        <FieldSkeleton label="w-24" />
        <FieldSkeleton label="w-20" />
      </div>
      <Skeleton className="h-(--size-element-lg) w-28" />
    </div>
  </div>;
}
