import type { ComponentProps } from "react";
import { cn, focusRing } from "@/lib/utils";

// Checkbox and Switch are native checkboxes, drawn with tokens. A Switch says
// a setting takes effect at once; a Checkbox is part of a form to submit.
export function Checkbox({ className, ...props }: Omit<ComponentProps<"input">, "type">) {
  return <input
    data-slot="checkbox"
    type="checkbox"
    className={cn(
      "size-(--size-icon-md) shrink-0 accent-(--color-accent) disabled:cursor-not-allowed",
      focusRing,
      className,
    )}
    {...props}
  />;
}

export function Switch({ className, ...props }: Omit<ComponentProps<"input">, "type" | "role">) {
  return <input
    data-slot="switch"
    type="checkbox"
    role="switch"
    className={cn(
      "relative h-5 w-8 shrink-0 cursor-pointer appearance-none rounded-element border border-border-control bg-background-hover",
      "transition-colors duration-(--duration-fast) ease-standard",
      "before:absolute before:top-px before:left-px before:size-4 before:rounded-inner before:bg-text-secondary before:transition-transform before:duration-(--duration-fast) before:ease-standard",
      "checked:border-accent checked:bg-accent checked:before:translate-x-3 checked:before:bg-on-accent",
      "disabled:cursor-not-allowed disabled:border-border-subtle disabled:before:bg-text-tertiary",
      focusRing,
      className,
    )}
    {...props}
  />;
}
