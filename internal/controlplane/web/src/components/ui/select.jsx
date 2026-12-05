import { ChevronDown } from "lucide-react";
import { cn } from "@/lib/utils";
import { controlBase } from "@/components/ui/input";

// Select is the browser's own select, with a chevron drawn over it, so it
// keeps the platform's keyboard and screen reader behaviour.
/** @param {{ className?: string, children?: import("react").ReactNode, [prop: string]: any }} props */
export function Select({ className, children, ...props }) {
  return <span data-slot="select" className={cn("relative inline-flex w-full min-w-0", className)}>
    <select className={cn(controlBase, "h-(--size-element-md) appearance-none pr-8 pl-3")} data-slot="select-control" {...props}>{children}</select>
    <ChevronDown className="pointer-events-none absolute top-1/2 right-2 size-(--size-icon-md) -translate-y-1/2 text-text-secondary" aria-hidden="true" />
  </span>;
}
