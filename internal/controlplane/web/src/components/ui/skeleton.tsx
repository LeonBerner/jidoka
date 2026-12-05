import type { ComponentProps } from "react";
import { cn } from "@/lib/utils";

// Skeleton holds a region's place while it loads, in the shape of what will
// fill it. It does not shimmer: nothing animates but a running job. The
// region that owns it sets aria-busy; a skeleton is hidden from screen readers.
const shapes: Record<"text" | "title" | "control" | "row" | "block", string> = {
  text: "h-(--text-sm--line-height) w-full",
  title: "h-(--text-lg--line-height) w-1/3",
  control: "h-(--size-element-md) w-full",
  row: "h-(--size-row-default) w-full",
  block: "h-24 w-full",
};

export function Skeleton({ shape = "text", className, ...props }: ComponentProps<"span"> & { shape?: keyof typeof shapes }) {
  return <span data-slot="skeleton" aria-hidden="true" className={cn("block rounded-inner bg-background-hover", shapes[shape], className)} {...props} />;
}
