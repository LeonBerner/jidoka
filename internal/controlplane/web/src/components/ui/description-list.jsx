import { createContext, useContext } from "react";
import { cn } from "@/lib/utils";

const Layout = createContext("columns");

// DescriptionList is facts about one thing, each a term beside its value: a
// runner's harnesses, a setting and what it is. The inline layout sets each
// term over its value and lets the facts wrap in a row, for the facts under a
// job's title, which an operator scans across instead of down.
export function DescriptionList({ label, layout = "columns", className, ...props }) {
  return <Layout.Provider value={layout}>
    <dl
      data-slot="description-list"
      data-layout={layout}
      aria-label={label}
      className={cn(
        "m-0 min-w-0 text-sm",
        layout === "inline"
          ? "flex flex-wrap gap-x-8 gap-y-3"
          : "grid grid-cols-[minmax(0,max-content)_minmax(0,1fr)] gap-x-6 gap-y-2",
        className,
      )}
      {...props}
    />
  </Layout.Provider>;
}

export function Description({ term, hint, className, children }) {
  const inline = useContext(Layout) === "inline";
  return <div className={cn(inline ? "flex min-w-0 flex-col gap-1" : "col-span-2 grid grid-cols-subgrid items-baseline", className)}>
    <dt className={cn(inline ? "text-xs text-text-secondary" : "text-text-secondary")}>{term}</dt>
    <dd className={cn("m-0 min-w-0 text-text-primary", inline && "flex min-h-(--text-sm--line-height) flex-wrap items-center gap-2 tabular-nums")}>
      {children}
      {hint && <p className="mt-1 text-xs text-text-tertiary">{hint}</p>}
    </dd>
  </div>;
}
