import { cn } from "@/lib/utils";

// value is a share, 0 to 1. A share is not a state, so the bar is ink, never a
// status hue.
export function Meter({ value, label, title, className }: { value: number; label: string; title?: string; className?: string }) {
  const share = Math.min(Math.max(value, 0), 1);
  return <span data-slot="meter" title={title} className={cn("inline-flex items-center justify-end gap-2 tabular-nums", className)}>
    <span aria-hidden="true" className="h-1 w-12 shrink-0 overflow-hidden rounded-inner bg-border-subtle max-sm:hidden">
      <span className="block h-full bg-text-secondary" style={{ width: `${share * 100}%` }} />
    </span>
    {label}
  </span>;
}
