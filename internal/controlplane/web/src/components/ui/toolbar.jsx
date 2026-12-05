import { cn } from "@/lib/utils";

// Toolbar is the one row of controls above a list: what narrows it on the
// left, what changes it on the right. On a narrow screen each group takes the
// full width, one above the other.
/** @param {{ label: string, className?: string, children?: import("react").ReactNode, [prop: string]: any }} props */
export function Toolbar({ label, className, ...props }) {
  return <div data-slot="toolbar" role="group" aria-label={label} className={cn("flex min-w-0 flex-wrap items-center justify-between gap-3 max-sm:[&>*]:w-full", className)} {...props} />;
}
