import type { ComponentProps, ReactNode } from "react";
import { cn } from "@/lib/utils";

// StatGrid is a row of figures in one frame, divided by hairlines: one
// container, not a card per number. Two across on a phone, four on a desktop.
export function StatGrid({ label, className, children, ...props }: Omit<ComponentProps<"dl">, "aria-label"> & { label: string }) {
  return <dl data-slot="stat-grid" aria-label={label} className={cn(
    "m-0 grid min-w-0 grid-cols-2 gap-px overflow-hidden rounded-container border border-border-subtle bg-border-subtle shadow-(--shadow-low) lg:grid-cols-4",
    className,
  )} {...props}>{children}</dl>;
}

// Stat is one figure: what it counts, the number in tabular figures, and a
// line that says what the number is made of. trend, when given, draws under
// the words, never behind them.
export function Stat({ label, value, detail, title, trend, className }: { label: string; value?: ReactNode; detail?: ReactNode; title?: string; trend?: ReactNode; className?: string }) {
  return <div data-slot="stat" title={title} className={cn("flex min-w-0 flex-col gap-1 bg-background-surface p-4", className)}>
    <dt className="text-xs font-medium text-text-secondary">{label}</dt>
    <dd className="m-0 text-xl font-semibold text-text-primary tabular-nums">{value}</dd>
    {detail && <dd className="m-0 text-xs text-pretty text-text-tertiary tabular-nums">{detail}</dd>}
    {trend && <dd className="m-0 mt-auto pt-2" aria-hidden="true">{trend}</dd>}
  </div>;
}
