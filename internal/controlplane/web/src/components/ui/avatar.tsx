import { useState } from "react";
import { cn } from "@/lib/utils";

const sizes: Record<"sm" | "md", string> = {
  sm: "size-6 text-xs",
  md: "size-10 text-base",
};

// initials are the first letters of the first two words of a name, or the
// first letter of a login.
function initials(name = ""): string {
  const words = name.replace(/^@/, "").trim().split(/\s+/).filter(Boolean);
  return words.slice(0, 2).map(word => word[0]).join("").toUpperCase();
}

// Avatar is a person's picture, square like every panel, or their initials on
// the neutral ground when they have none or it fails to load. It is beside
// their name, so it says nothing to a screen reader.
export function Avatar({ src, name, size = "sm", className = "" }: {
  src?: string;
  name?: string;
  size?: keyof typeof sizes;
  className?: string;
}) {
  const [failed, setFailed] = useState(false);
  const box = cn("inline-flex shrink-0 items-center justify-center overflow-hidden rounded-element bg-background-hover", sizes[size], className);
  if (src && !failed) return <img data-slot="avatar" src={src} alt="" aria-hidden="true" onError={() => setFailed(true)} className={cn(box, "object-cover")} />;
  return <span data-slot="avatar" aria-hidden="true" className={cn(box, "font-medium text-text-secondary")}>{initials(name)}</span>;
}
