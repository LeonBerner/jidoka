import { createContext, useContext, type ComponentProps, type ReactNode } from "react";
import { cn } from "@/lib/utils";

type Layout = "columns" | "inline" | "rows";

const LayoutContext = createContext<Layout>("columns");

// DescriptionList is facts about one thing, each a term beside its value: a
// runner's harnesses, a setting and what it is. The inline layout sets each
// term over its value and lets the facts wrap in a row, for the facts under a
// job's title, which an operator scans across instead of down. The rows
// layout rules each fact off from the next, a term beside its value and over
// it on a phone, for a page of settings whose values carry a hint each.
export function DescriptionList({ label, layout = "columns", className, ...props }: Omit<ComponentProps<"dl">, "aria-label"> & { label: string; layout?: Layout }) {
  return <LayoutContext.Provider value={layout}>
    <dl
      data-slot="description-list"
      data-layout={layout}
      aria-label={label}
      className={cn(
        "m-0 min-w-0 text-sm",
        layouts[layout],
        className,
      )}
      {...props}
    />
  </LayoutContext.Provider>;
}

const layouts: Record<Layout, string> = {
  columns: "grid grid-cols-[minmax(0,max-content)_minmax(0,1fr)] gap-x-6 gap-y-2",
  inline: "flex flex-wrap gap-x-8 gap-y-3",
  rows: "grid grid-cols-1 sm:grid-cols-[minmax(0,max-content)_minmax(0,1fr)] sm:gap-x-6",
};

const items: Record<Layout, string> = {
  columns: "col-span-2 grid grid-cols-subgrid items-baseline",
  inline: "flex min-w-0 flex-col gap-1",
  rows: "flex min-w-0 flex-col gap-1 border-t border-border-subtle py-3 first:border-t-0 sm:col-span-2 sm:grid sm:grid-cols-subgrid sm:items-baseline sm:gap-x-6",
};

export function Description({ term, hint, className, children }: { term: ReactNode; hint?: ReactNode; className?: string; children?: ReactNode }) {
  const layout = useContext(LayoutContext);
  const inline = layout === "inline";
  return <div className={cn(items[layout], className)}>
    <dt className={cn(inline ? "text-xs text-text-secondary" : "text-text-secondary")}>{term}</dt>
    <dd className={cn("m-0 min-w-0 text-text-primary", inline && "flex min-h-(--text-sm--line-height) flex-wrap items-center gap-2 tabular-nums")}>
      {children}
      {hint && <p className="mt-1 text-xs text-text-tertiary">{hint}</p>}
    </dd>
  </div>;
}
