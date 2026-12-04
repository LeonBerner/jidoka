import { cva } from "class-variance-authority";
import { cn, focusRing, pressable } from "@/lib/utils";
import { Tooltip } from "@/components/ui/tooltip";

const iconButtonVariants = cva(
  cn(
    "inline-flex shrink-0 items-center justify-center rounded-element border border-transparent text-text-secondary",
    "hover:bg-background-hover hover:text-text-primary",
    "disabled:cursor-not-allowed disabled:bg-transparent disabled:text-text-tertiary",
    "[&_svg]:size-(--size-icon-md) [&_svg]:shrink-0",
    pressable,
    focusRing,
  ),
  {
    variants: {
      size: { sm: "size-(--size-element-sm)", md: "size-(--size-element-md)" },
    },
    defaultVariants: { size: "md" },
  },
);

// IconButton is a button with only an icon. Its label is both its accessible
// name and its tooltip, so the words a pointer sees are the words a screen
// reader hears.
export function IconButton({ label, size, className, children, type = "button", ...props }) {
  return <Tooltip content={label}>
    <button data-slot="icon-button" type={type} aria-label={label} className={cn(iconButtonVariants({ size }), className)} {...props}>
      {children}
    </button>
  </Tooltip>;
}
