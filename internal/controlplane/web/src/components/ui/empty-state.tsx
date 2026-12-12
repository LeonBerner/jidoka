import { useId, type ReactNode } from "react";
import { cn } from "@/lib/utils";
import { Figure, type FigureName } from "@/components/ui/figure";

// EmptyState fills a list with nothing in it yet: what belongs here, then the
// one action that fills it. figure names a Hairline figure from figure.tsx;
// it heads the state, centred over the words, with its read-out under it.
// children may hold several blocks, such as a sentence and a snippet to copy.
export function EmptyState({ title, figure, action, className, children }: {
  title: string;
  figure?: FigureName;
  action?: ReactNode;
  className?: string;
  children?: ReactNode;
}) {
  const titleId = useId();
  return <section data-slot="empty-state" aria-labelledby={titleId} className={cn(
    "flex flex-col gap-3 rounded-container border border-dashed border-border-strong bg-background-surface px-6 py-8 text-text-primary",
    figure ? "items-center text-center" : "items-start",
    className,
  )}>
    {figure && <Figure name={figure} readOut className="mb-1 w-60 max-w-full" />}
    <div className="flex w-full max-w-(--size-prose) flex-col gap-1">
      <h2 id={titleId} className="text-md font-medium text-balance text-text-primary">{title}</h2>
      {children && <div className="flex flex-col gap-3 text-base text-pretty text-text-secondary [&_p_a]:text-text-primary [&_p_a]:underline [&_p_a]:underline-offset-2">{children}</div>}
    </div>
    {action && <div className="flex flex-wrap items-center gap-2">{action}</div>}
  </section>;
}
