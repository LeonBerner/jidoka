import type { ComponentProps } from "react";
import { ExternalLink } from "lucide-react";
import { cn, focusRing } from "@/lib/utils";

// A link inside text is ink, underlined, never a hue.
export function TextLink({ href, external = false, className, children, ...props }: ComponentProps<"a"> & { href: string; external?: boolean }) {
  return <a
    data-slot="text-link"
    href={href}
    target={external ? "_blank" : undefined}
    rel={external ? "noreferrer" : undefined}
    className={cn(
      "inline-flex items-center gap-1 rounded-inner text-text-primary underline decoration-border-control underline-offset-2",
      "transition-colors duration-(--duration-fast) ease-standard hover:decoration-current",
      "[&_svg]:size-(--size-icon-sm) [&_svg]:shrink-0",
      focusRing,
      className,
    )}
    {...props}
  >
    {children}
    {external && <>
      <ExternalLink aria-hidden="true" />
      <span className="sr-only"> (opens in a new tab)</span>
    </>}
  </a>;
}
