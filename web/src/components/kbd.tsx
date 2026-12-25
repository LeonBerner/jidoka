import type { ReactNode } from "react";

export function Kbd({ children }: { children?: ReactNode }) {
  return <kbd className="inline-flex h-5 min-w-5 items-center justify-center rounded-inner border border-border-subtle bg-background-body px-1 font-sans text-xs text-text-secondary">{children}</kbd>;
}
