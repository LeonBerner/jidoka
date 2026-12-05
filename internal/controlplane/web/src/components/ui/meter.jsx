import { cn } from "@/lib/utils";

// Meter shows a share, 0 to 1, as a short neutral bar beside its percentage.
// A share is not a state, so the bar is ink, never a status hue; the words
// carry the number and the bar only lets a column be scanned. On a phone the
// bar steps aside and the number stays.
/** @param {{ value: number, label: string, title?: string, className?: string }} props */
export function Meter({ value, label, title, className }) {
  const share = Math.min(Math.max(value, 0), 1);
  return <span data-slot="meter" title={title} className={cn("inline-flex items-center justify-end gap-2 tabular-nums", className)}>
    <span aria-hidden="true" className="h-1 w-12 shrink-0 overflow-hidden rounded-inner bg-border-subtle max-sm:hidden">
      <span className="block h-full bg-text-secondary" style={{ width: `${share * 100}%` }} />
    </span>
    {label}
  </span>;
}
