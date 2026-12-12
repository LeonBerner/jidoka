import { clsx, type ClassValue } from "clsx";
import { twMerge } from "tailwind-merge";

export function cn(...inputs: ClassValue[]): string {
  return twMerge(clsx(inputs));
}

// focusRing is the one keyboard focus state: a 2px ink outline, 2px out.
export const focusRing = "focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-solid focus-visible:outline-(color:--focus-outline-color)";

// cardGrid lays cards out as many to a row as fit, each at least 18rem wide,
// and one to a row on a phone.
export const cardGrid = "grid grid-cols-[repeat(auto-fill,minmax(min(100%,--spacing(72)),1fr))] gap-3";

// pressable gives a control its colour transition and a 1px press.
export const pressable = "transition-colors duration-(--duration-fast) ease-standard active:not-disabled:translate-y-px";
