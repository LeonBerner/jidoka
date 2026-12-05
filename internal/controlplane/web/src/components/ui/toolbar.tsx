import type { ComponentProps } from "react";
import { cn } from "@/lib/utils";

// Toolbar is the one row of controls above a list: what narrows it on the
// left, what changes it on the right. On a narrow screen each group takes the
// full width, one above the other.
export function Toolbar({ label, className, ...props }: Omit<ComponentProps<"div">, "aria-label"> & { label: string }) {
  return <div data-slot="toolbar" role="group" aria-label={label} className={cn("flex min-w-0 flex-wrap items-center justify-between gap-3 max-sm:[&>*]:w-full", className)} {...props} />;
}
