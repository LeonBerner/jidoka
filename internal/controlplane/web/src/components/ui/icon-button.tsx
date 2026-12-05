import type { ComponentProps, ReactNode } from "react";
import { cva, type VariantProps } from "class-variance-authority";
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

export type IconButtonSize = NonNullable<VariantProps<typeof iconButtonVariants>["size"]>;

type Common = { label: string; size?: IconButtonSize; className?: string; children?: ReactNode };
type AsLink = Common & Omit<ComponentProps<"a">, keyof Common | "href"> & { href: string };
type AsButton = Common & Omit<ComponentProps<"button">, keyof Common | "href"> & { href?: undefined };

// IconButton is a button with only an icon. Its label is both its accessible
// name and its tooltip, so the words a pointer sees are the words a screen
// reader hears. With an href it is a link that looks the same, for an icon
// that goes somewhere instead of doing something.
export function IconButton({ label, size, className, children, ...props }: AsLink | AsButton) {
  const classes = cn(iconButtonVariants({ size }), className);
  return <Tooltip content={label}>
    {props.href !== undefined
      ? <a data-slot="icon-button" aria-label={label} className={classes} {...props}>{children}</a>
      : <button data-slot="icon-button" aria-label={label} className={classes} {...props} type={props.type ?? "button"}>{children}</button>}
  </Tooltip>;
}
