import { useState, type ComponentProps, type MouseEvent, type ReactNode } from "react";
import { ChevronRight } from "lucide-react";
import { cn, focusRing } from "@/lib/utils";

// Disclosure folds away detail a person opens on purpose. It is the browser's
// details element, so it opens from the keyboard with Enter or Space. Given a
// title it is a section of the page, never a card: the title in strong ink, the
// summary beside it in quiet ink, a rule above. Without one, summary is the
// whole line, such as a job's prompt or a workspace restore. Given open, the
// caller holds whether it is open and onOpenChange hears each toggle;
// otherwise it holds that itself. A section's children stay in the page while
// closed, so find-in-page reaches them; a line's render only while it is open,
// since what it holds can be a long log.
export function Disclosure({ title, summary, open: held, defaultOpen = false, onOpenChange, className, summaryClassName, children, ...props }: Omit<ComponentProps<"details">, "title" | "open" | "onToggle"> & {
  title?: ReactNode;
  summary?: ReactNode;
  open?: boolean;
  defaultOpen?: boolean;
  onOpenChange?: (open: boolean) => void;
  summaryClassName?: string;
}) {
  const [own, setOwn] = useState(defaultOpen);
  const open = held ?? own;
  const section = title !== undefined;
  function toggle(event: MouseEvent) {
    event.preventDefault();
    if (held === undefined) setOwn(!open);
    onOpenChange?.(!open);
  }
  return <details data-slot="disclosure" open={open} className={cn("group min-w-0", section && "border-t border-border-subtle", className)} {...props}>
    <summary
      onClick={toggle}
      className={cn(
        "flex cursor-pointer list-none items-center rounded-element select-none [&::-webkit-details-marker]:hidden",
        section
          ? "min-h-(--size-row-default) flex-wrap gap-x-3 gap-y-1 py-2"
          : "min-h-(--size-row-compact) gap-2 text-sm text-text-secondary transition-colors duration-(--duration-fast) ease-standard hover:text-text-primary [&_svg]:size-(--size-icon-sm) [&_svg]:shrink-0",
        focusRing,
        summaryClassName,
      )}
    >
      <ChevronRight
        data-slot="disclosure-chevron"
        aria-hidden="true"
        className={cn(
          "shrink-0 transition-transform ease-standard group-open:rotate-90",
          section ? "size-(--size-icon-md) text-text-secondary duration-(--duration-medium)" : "text-text-tertiary duration-(--duration-fast)",
        )}
      />
      {section ? <>
        <span className="text-md font-semibold text-text-primary">{title}</span>
        {summary && <span className="text-sm text-text-tertiary">{summary}</span>}
      </> : summary}
    </summary>
    {section ? <div className="flex flex-col gap-6 pt-4">{children}</div> : open && children}
  </details>;
}
