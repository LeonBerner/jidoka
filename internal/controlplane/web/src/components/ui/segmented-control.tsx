import type { LucideIcon } from "lucide-react";
import { cn, focusRing, pressable } from "@/lib/utils";

// SegmentedControl picks one of a few views or filters, each a pressed or
// unpressed button in one 32px track. The chosen one is lifted onto the
// surface in ink and medium weight, so it never rests on colour alone. An
// option may carry a count, in tabular figures. On a narrow screen the track
// wraps rather than cut an option off, and each button's hit area reaches
// the 44px a finger needs. An option marked mono, such as a step name, is
// set in the code face.
export function SegmentedControl<V extends string | number>({ label, options, value, onChange, className }: {
  label: string;
  options: readonly { value: V; label: string; count?: number; icon?: LucideIcon; mono?: boolean }[];
  value: V;
  onChange: (value: V) => void;
  className?: string;
}) {
  return <div data-slot="segmented-control" role="group" aria-label={label} className={cn("inline-flex max-w-full min-w-0 flex-wrap gap-1 rounded-element bg-background-hover p-1", className)}>
    {options.map(option => {
      const Icon = option.icon;
      const pressed = option.value === value;
      return <button
        key={option.value}
        type="button"
        data-value={option.value}
        aria-pressed={pressed}
        onClick={() => onChange(option.value)}
        className={cn(
          "relative inline-flex h-6 items-center gap-2 rounded-inner border border-transparent px-2 text-sm whitespace-nowrap text-text-secondary",
          "after:absolute after:inset-x-0 after:-inset-y-2 after:content-[''] hover:text-text-primary",
          "aria-pressed:border-border-subtle aria-pressed:bg-background-surface aria-pressed:font-medium aria-pressed:text-text-primary aria-pressed:shadow-(--shadow-low)",
          "[&_svg]:size-(--size-icon-sm) [&_svg]:shrink-0",
          pressable,
          focusRing,
          option.mono && "font-mono",
        )}
      >
        {Icon && <Icon aria-hidden="true" />}
        {option.label}
        {option.count !== undefined && <span data-slot="segmented-count" className="font-normal text-text-secondary tabular-nums">{option.count}</span>}
      </button>;
    })}
  </div>;
}
