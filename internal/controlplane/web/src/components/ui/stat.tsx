import type { ComponentProps, ReactNode } from "react";
import { cn } from "@/lib/utils";

// One frame divided by hairlines, not a card per number.
export function StatGrid({ label, className, children, ...props }: Omit<ComponentProps<"dl">, "aria-label"> & { label: string }) {
  return <dl data-slot="stat-grid" aria-label={label} className={cn(
    "m-0 grid min-w-0 grid-cols-2 gap-px overflow-hidden rounded-container border border-border-subtle bg-border-subtle shadow-(--shadow-low) lg:grid-cols-4",
    className,
  )} {...props}>{children}</dl>;
}

// detail says what the number is made of.
export function Stat({ label, value, detail, title, trend, className }: { label: string; value?: ReactNode; detail?: ReactNode; title?: string; trend?: ReactNode; className?: string }) {
  return <div data-slot="stat" title={title} className={cn("flex min-w-0 flex-col gap-1 bg-background-surface p-4", className)}>
    <dt className="text-xs font-medium text-text-secondary">{label}</dt>
    <dd className="m-0 text-lg font-medium text-text-primary tabular-nums">{value}</dd>
    {detail && <dd className="m-0 text-xs text-pretty text-text-tertiary tabular-nums">{detail}</dd>}
    {trend && <dd className="m-0 mt-auto pt-2" aria-hidden="true">{trend}</dd>}
  </div>;
}
