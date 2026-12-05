import type { ComponentProps } from "react";
import { cn, focusRing } from "@/lib/utils";

// controlBase is what every text control shares: the 3:1 control border, the
// surface ground and the focus ring. aria-invalid turns the border to stopped.
export const controlBase = cn(
  "w-full min-w-0 rounded-element border border-border-control bg-background-surface text-base text-text-primary",
  "placeholder:text-text-tertiary",
  "transition-colors duration-(--duration-fast) ease-standard",
  "disabled:cursor-not-allowed disabled:bg-background-hover disabled:text-text-tertiary",
  "aria-invalid:border-(--status-stopped)",
  focusRing,
);

export function Input({ className, type = "text", ...props }: ComponentProps<"input">) {
  return <input data-slot="input" type={type} className={cn(controlBase, "h-(--size-element-md) px-3", className)} {...props} />;
}

export function Textarea({ className, rows = 4, ...props }: ComponentProps<"textarea">) {
  return <textarea data-slot="textarea" rows={rows} className={cn(controlBase, "block resize-y px-3 py-2", className)} {...props} />;
}
