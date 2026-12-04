import { cn } from "@/lib/utils";

// DescriptionList is facts about one thing, each a term beside its value:
// the source and repository under a job's title, a setting and what it is.
export function DescriptionList({ label, className, ...props }) {
  return <dl data-slot="description-list" aria-label={label} className={cn("m-0 grid min-w-0 grid-cols-[minmax(0,max-content)_minmax(0,1fr)] gap-x-6 gap-y-2 text-sm", className)} {...props} />;
}

export function Description({ term, hint, children }) {
  return <div className="col-span-2 grid grid-cols-subgrid items-baseline">
    <dt className="text-text-secondary">{term}</dt>
    <dd className="m-0 min-w-0 text-text-primary">
      {children}
      {hint && <p className="mt-1 text-xs text-text-tertiary">{hint}</p>}
    </dd>
  </div>;
}
