import { cn } from "@/lib/utils";

// The Jidoka mark: an andon cord hanging from its rail, drawn as a J in the text colour.
export function BrandMark({ className }: { className?: string }) {
  return (
    <svg className={className} viewBox="0 0 32 32" fill="currentColor" aria-hidden="true" focusable="false">
      <path d="M2 4H30V8H2Z" />
      <path d="M18 8H22V20A9 9 0 0 1 4 20H8A5 5 0 0 0 18 20Z" />
      <circle cx="6" cy="20" r="4" />
    </svg>
  );
}

// Brand is the lockup: the mark at 20px beside the word, 8px apart. It takes
// the colour of the text around it, so it is ink on every ground.
export function Brand({ className }: { className?: string }) {
  return (
    <div data-slot="brand" className={cn("flex items-center gap-2 font-sans text-base font-semibold", className)}>
      <BrandMark className="size-5 shrink-0" />
      <span>Jidoka</span>
    </div>
  );
}
