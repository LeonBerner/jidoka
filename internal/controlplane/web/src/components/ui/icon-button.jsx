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
// reader hears. With an href it is a link that looks the same, for an icon
// that goes somewhere instead of doing something.
/** @param {{ label: string, size?: string, className?: string, children?: import("react").ReactNode, href?: string, type?: string, [prop: string]: any }} props */
export function IconButton({ label, size, className, children, href, type = "button", ...props }) {
  const classes = cn(iconButtonVariants({ size }), className);
  return <Tooltip content={label}>
    {href
      ? <a data-slot="icon-button" href={href} aria-label={label} className={classes} {...props}>{children}</a>
      : <button data-slot="icon-button" type={type} aria-label={label} className={classes} {...props}>{children}</button>}
  </Tooltip>;
}
