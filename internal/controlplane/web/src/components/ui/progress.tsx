import { cn } from "@/lib/utils";

// Progress shows how many of a few steps are done, one segment a step. Done
// segments are the done state's solid; the rest are a strong rule, so the
// whole length shows. valueText is what a screen reader hears instead of the
// bare numbers.
export function Progress({ value, max, label, valueText, className = "" }: { value: number; max: number; label?: string; valueText?: string; className?: string }) {
  const done = Math.max(0, Math.min(value, max));
  return <div
    data-slot="progress"
    role="progressbar"
    aria-label={label}
    aria-valuemin={0}
    aria-valuemax={max}
    aria-valuenow={done}
    aria-valuetext={valueText}
    className={cn("flex h-1 min-w-0 gap-1", className)}
  >
    {Array.from({ length: max }, (_, index) => <span
      key={index}
      data-done={index < done || undefined}
      className={cn("h-full min-w-0 flex-1 rounded-inner", index < done ? "bg-(--status-done)" : "bg-border-strong")}
    />)}
  </div>;
}
