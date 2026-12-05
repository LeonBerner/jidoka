import { cn } from "@/lib/utils";

// Skeleton holds a region's place while it loads, in the shape of what will
// fill it. It does not shimmer: nothing animates but a running job. The
// region that owns it sets aria-busy; a skeleton is hidden from screen readers.
const shapes = {
  text: "h-(--text-sm--line-height) w-full",
  title: "h-(--text-lg--line-height) w-1/3",
  control: "h-(--size-element-md) w-full",
  row: "h-(--size-row-default) w-full",
  block: "h-24 w-full",
};

/** @param {{ shape?: string, className?: string, [prop: string]: any }} props */
export function Skeleton({ shape = "text", className, ...props }) {
  return <span data-slot="skeleton" aria-hidden="true" className={cn("block rounded-inner bg-background-hover", shapes[shape], className)} {...props} />;
}
