import React, { useId, type ComponentProps, type ReactNode } from "react";
import { cn } from "@/lib/utils";

// Section is one part of the job page under a heading, ruled off from the part
// before it. The page sits on the shell's panel, so its parts are sections of
// it, never panels of their own.
export function Section({ title, actions, className, children, ...props }: Omit<ComponentProps<"section">, "title"> & { title: ReactNode; actions?: ReactNode }) {
  const headingId = useId();
  return <section aria-labelledby={headingId} className={cn("flex min-w-0 flex-col gap-3 border-t border-border-subtle pt-4 first:border-t-0 first:pt-0", className)} {...props}>
    <header className="flex min-w-0 flex-wrap items-center justify-between gap-x-3 gap-y-1">
      <h2 id={headingId} className="text-md font-medium text-balance text-text-primary">{title}</h2>
      {actions && <div className="flex min-w-0 items-center gap-2">{actions}</div>}
    </header>
    {children}
  </section>;
}
