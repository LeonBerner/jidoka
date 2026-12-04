import { cn, focusRing, pressable } from "@/lib/utils";

// SegmentedControl picks one of a few values that change a view in place: a
// time range, a grouping, a filter. Each option is a pressed or unpressed
// button, so a keyboard reaches each one and a screen reader hears which is on.
// A long list scrolls inside its frame rather than wrapping a label.
export function SegmentedControl({ label, options, value, onChange, className }) {
  return <div data-slot="segmented-control" role="group" aria-label={label} className={cn(
    "inline-flex max-w-full min-w-0 shrink-0 gap-1 overflow-x-auto rounded-element border border-border-control bg-background-surface p-px",
    className,
  )}>
    {options.map(option => <button
      key={option.value}
      type="button"
      aria-pressed={option.value === value}
      onClick={() => onChange(option.value)}
      className={cn(
        "inline-flex h-(--size-element-sm) shrink-0 items-center rounded-inner px-3 text-sm whitespace-nowrap text-text-secondary tabular-nums",
        "hover:text-text-primary aria-pressed:bg-background-hover aria-pressed:font-medium aria-pressed:text-text-primary",
        pressable,
        focusRing,
        option.mono && "font-mono",
      )}
    >{option.label}</button>)}
  </div>;
}
