import type { ReactNode } from "react";
import { LoaderCircle, OctagonX, RotateCw } from "lucide-react";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";

// ErrorBanner says what broke and what to do, in the stopped colours, with a
// Retry button when the thing that broke was a load.
export function ErrorBanner({ message, onRetry, retrying = false, className, children }: {
  message?: string;
  onRetry?: () => void;
  retrying?: boolean;
  className?: string;
  children?: ReactNode;
}) {
  const body = message ?? children;
  if (!body) return null;
  return <div data-slot="error-banner" role="alert" className={cn("flex flex-wrap items-center justify-between gap-3 rounded-container bg-(--status-stopped-tint) px-4 py-3 text-base text-(--status-stopped-fg)", className)}>
    <div className="flex min-w-0 items-start gap-2">
      <span className="flex h-5 shrink-0 items-center"><OctagonX className="size-(--size-icon-md)" aria-hidden="true" /></span>
      <p className="min-w-0 text-pretty">{body}</p>
    </div>
    {onRetry && <Button size="sm" onClick={onRetry} disabled={retrying} aria-busy={retrying || undefined}>
      {retrying
        ? <LoaderCircle className="motion-safe:animate-spin-running" aria-hidden="true" />
        : <RotateCw aria-hidden="true" />}
      {retrying ? "Retrying" : "Retry"}
    </Button>}
  </div>;
}
