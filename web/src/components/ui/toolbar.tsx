import type { ComponentProps } from "react";
import { cn } from "@/lib/utils";

export function Toolbar({ label, className, ...props }: Omit<ComponentProps<"div">, "aria-label"> & { label: string }) {
  return <div data-slot="toolbar" role="group" aria-label={label} className={cn("flex min-w-0 flex-wrap items-center justify-between gap-3 max-sm:[&>*]:w-full", className)} {...props} />;
}
