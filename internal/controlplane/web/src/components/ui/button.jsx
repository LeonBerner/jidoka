import { Slot } from "@radix-ui/react-slot";
import { cva } from "class-variance-authority";
import { cn, focusRing, pressable } from "@/lib/utils";

// Button is a verb and its object: "Start job", "Revoke token". The primary
// button is the ink itself, not a hue; destructive is the one button with a
// state colour, because it stops something.
export const buttonVariants = cva(
  cn(
    "inline-flex shrink-0 items-center justify-center gap-2 whitespace-nowrap rounded-element border font-medium",
    "[&_svg]:size-(--size-icon-md) [&_svg]:shrink-0",
    "disabled:cursor-not-allowed disabled:border-border-subtle disabled:bg-background-hover disabled:text-text-tertiary",
    pressable,
    focusRing,
  ),
  {
    variants: {
      variant: {
        primary: "border-accent bg-accent text-on-accent hover:border-accent-hover hover:bg-accent-hover",
        secondary: "border-border-control bg-background-surface text-text-primary shadow-(--shadow-low) hover:bg-background-hover",
        ghost: "border-transparent bg-transparent text-text-secondary hover:bg-background-hover hover:text-text-primary disabled:border-transparent disabled:bg-transparent",
        destructive: "border-(--status-stopped-fg) bg-background-surface text-(--status-stopped-fg) hover:bg-(--status-stopped-tint)",
      },
      size: {
        sm: "h-(--size-element-sm) px-2 text-sm",
        md: "h-(--size-element-md) px-3 text-base",
        lg: "h-(--size-element-lg) px-4 text-base",
      },
    },
    defaultVariants: { variant: "secondary", size: "md" },
  },
);

/** @param {{ className?: string, variant?: string, size?: string, asChild?: boolean, type?: "button" | "submit" | "reset", [prop: string]: any }} props */
export function Button({ className, variant, size, asChild = false, type, ...props }) {
  const Component = asChild ? Slot : "button";
  return <Component
    data-slot="button"
    type={asChild ? type : type ?? "button"}
    className={cn(buttonVariants({ variant, size }), className)}
    {...props}
  />;
}
