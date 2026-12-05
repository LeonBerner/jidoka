import { useId, type ComponentProps, type ReactNode } from "react";
import { cn } from "@/lib/utils";

// Panel is the one container: a surface with a hairline edge. A panel never
// holds another panel; a second group inside it is a PanelSection, divided by
// a rule. A titled panel is a region named by its title; titleId names the
// heading when something else points at it.
export function Panel({ title, titleId, actions, className, children, ...props }: Omit<ComponentProps<"section">, "title"> & { title?: ReactNode; titleId?: string; actions?: ReactNode }) {
  const generated = useId();
  const headingId = titleId || generated;
  return <section data-slot="panel" aria-labelledby={title ? headingId : undefined} className={cn("min-w-0 rounded-container border border-border-subtle bg-background-surface shadow-(--shadow-low)", className)} {...props}>
    {(title || actions) && <header className="flex min-h-(--size-row-default) flex-wrap items-center justify-between gap-x-3 gap-y-1 border-b border-border-subtle px-4 py-1">
      {title && <h2 id={headingId} className="text-md font-semibold text-balance text-text-primary">{title}</h2>}
      {actions && <div className="flex min-w-0 items-center gap-2">{actions}</div>}
    </header>}
    {children}
  </section>;
}

export function PanelSection({ className, ...props }: ComponentProps<"div">) {
  return <div data-slot="panel-section" className={cn("flex flex-col gap-3 p-4 [&+&]:border-t [&+&]:border-border-subtle", className)} {...props} />;
}
