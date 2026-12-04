import { cn } from "@/lib/utils";

// EmptyState fills a list with nothing in it yet: what belongs here, then the
// one action that fills it. figure is the slot for a Hairline line figure
// (#20); without one the state is words and a button.
export function EmptyState({ title, figure, action, className, children }) {
  return <div data-slot="empty-state" className={cn("flex flex-col items-start gap-3 rounded-container border border-dashed border-border-strong px-6 py-8", className)}>
    {figure && <div className="text-text-tertiary" aria-hidden="true">{figure}</div>}
    <div className="flex max-w-(--size-prose) flex-col gap-1">
      <h2 className="text-md font-semibold text-balance text-text-primary">{title}</h2>
      {children && <p className="text-base text-pretty text-text-secondary">{children}</p>}
    </div>
    {action}
  </div>;
}
