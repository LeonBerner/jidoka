import { clsx, type ClassValue } from "clsx";
import { twMerge } from "tailwind-merge";

export function cn(...inputs: ClassValue[]): string {
  return twMerge(clsx(inputs));
}

export const focusRing = "focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-solid focus-visible:outline-(color:--focus-outline-color)";

export const cardGrid = "grid grid-cols-[repeat(auto-fill,minmax(min(100%,--spacing(72)),1fr))] gap-3";

export const pressable = "transition-colors duration-(--duration-fast) ease-standard active:not-disabled:translate-y-px";
