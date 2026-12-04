import { useState } from "react";
import { ChevronRight } from "lucide-react";
import { cn, focusRing } from "@/lib/utils";

// Disclosure is a summary line that opens to show more: a job's prompt, a
// workspace restore's log. It is the browser's details element, so it opens
// from the keyboard with Enter or Space. Given open, the caller holds whether
// it is open and onOpenChange hears each toggle; otherwise it holds that
// itself. Children render only while it is open.
export function Disclosure({ summary, open: held, defaultOpen = false, onOpenChange, className, summaryClassName, children, ...props }) {
  const [own, setOwn] = useState(defaultOpen);
  const open = held ?? own;
  function toggle(event) {
    event.preventDefault();
    if (held === undefined) setOwn(!open);
    onOpenChange?.(!open);
  }
  return <details data-slot="disclosure" open={open} className={cn("group min-w-0", className)} {...props}>
    <summary
      onClick={toggle}
      className={cn(
        "flex min-h-(--size-row-compact) cursor-pointer list-none items-center gap-2 rounded-element text-sm text-text-secondary select-none [&::-webkit-details-marker]:hidden",
        "transition-colors duration-(--duration-fast) ease-standard hover:text-text-primary",
        "[&_svg]:size-(--size-icon-sm) [&_svg]:shrink-0",
        focusRing,
        summaryClassName,
      )}
    >
      <ChevronRight data-slot="disclosure-chevron" className="text-text-tertiary transition-transform duration-(--duration-fast) ease-standard group-open:rotate-90" aria-hidden="true" />
      {summary}
    </summary>
    {open && children}
  </details>;
}
