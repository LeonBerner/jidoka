import { useId } from "react";
import { cn } from "@/lib/utils";
import { Figure } from "@/components/ui/figure";

// EmptyState fills a list with nothing in it yet: what belongs here, then the
// one action that fills it. figure names a Hairline figure from figure.jsx;
// it stands beside the words, or above them on a narrow screen. children may
// hold several blocks, such as a sentence and a snippet to copy.
/** @param {{ title: string, figure?: string, action?: import("react").ReactNode, className?: string, children?: import("react").ReactNode }} props */
export function EmptyState({ title, figure, action, className, children }) {
  const titleId = useId();
  return <section data-slot="empty-state" aria-labelledby={titleId} className={cn(
    "flex flex-col-reverse gap-6 rounded-container border border-dashed border-border-strong bg-background-surface px-6 py-8 text-text-primary",
    "sm:flex-row sm:items-center sm:justify-between",
    className,
  )}>
    <div className="flex min-w-0 flex-col items-start gap-3">
      <div className="flex w-full max-w-(--size-prose) flex-col gap-1">
        <h2 id={titleId} className="text-md font-semibold text-balance text-text-primary">{title}</h2>
        {children && <div className="flex flex-col gap-3 text-base text-pretty text-text-secondary [&_p_a]:text-text-primary [&_p_a]:underline [&_p_a]:underline-offset-2">{children}</div>}
      </div>
      {action && <div className="flex flex-wrap items-center gap-2">{action}</div>}
    </div>
    {figure && <Figure name={figure} className="max-w-40 shrink-0 sm:max-w-60" />}
  </section>;
}
