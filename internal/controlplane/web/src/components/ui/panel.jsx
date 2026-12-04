import { cn } from "@/lib/utils";

// Panel is the one container: a surface with a hairline edge. A panel never
// holds another panel; a second group inside it is a PanelSection, divided by
// a rule.
export function Panel({ title, actions, className, children, ...props }) {
  return <section data-slot="panel" className={cn("min-w-0 rounded-container border border-border-subtle bg-background-surface shadow-(--shadow-low)", className)} {...props}>
    {(title || actions) && <header className="flex min-h-(--size-row-default) items-center justify-between gap-3 border-b border-border-subtle px-4">
      {title && <h2 className="text-md font-semibold text-balance text-text-primary">{title}</h2>}
      {actions && <div className="flex items-center gap-2">{actions}</div>}
    </header>}
    {children}
  </section>;
}

export function PanelSection({ className, ...props }) {
  return <div data-slot="panel-section" className={cn("flex flex-col gap-3 p-4 [&+&]:border-t [&+&]:border-border-subtle", className)} {...props} />;
}
