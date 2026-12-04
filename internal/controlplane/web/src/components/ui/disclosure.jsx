import { ChevronRight } from "lucide-react";
import { cn, focusRing } from "@/lib/utils";

// Disclosure folds away detail a person opens on purpose. It is the
// browser's own details element, so Enter and Space open it and it needs no
// script. It is a section of the page, never a card, so what it holds may be
// framed.
export function Disclosure({ title, summary, defaultOpen = false, className, children }) {
  return <details data-slot="disclosure" open={defaultOpen || undefined} className={cn("group min-w-0 border-t border-border-subtle", className)}>
    <summary className={cn(
      "flex min-h-(--size-row-default) cursor-pointer list-none flex-wrap items-center gap-x-3 gap-y-1 rounded-element py-2 [&::-webkit-details-marker]:hidden",
      focusRing,
    )}>
      <ChevronRight aria-hidden="true" className="size-(--size-icon-md) shrink-0 text-text-secondary transition-transform duration-(--duration-medium) ease-standard group-open:rotate-90" />
      <span className="text-md font-semibold text-text-primary">{title}</span>
      {summary && <span className="text-sm text-text-tertiary">{summary}</span>}
    </summary>
    <div className="flex flex-col gap-6 pt-4">{children}</div>
  </details>;
}
