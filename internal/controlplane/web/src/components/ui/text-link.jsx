import { ExternalLink } from "lucide-react";
import { cn, focusRing } from "@/lib/utils";

// TextLink is a link inside text: ink, underlined, never a hue. An external
// link opens in a new tab, carries the external icon, and says so to a screen
// reader.
/** @param {{ href: string, external?: boolean, className?: string, children?: import("react").ReactNode, [prop: string]: any }} props */
export function TextLink({ href, external = false, className, children, ...props }) {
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
