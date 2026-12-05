import { useEffect, useRef, type KeyboardEvent } from "react";
import { LoaderCircle } from "lucide-react";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";

// ConfirmInline asks in place, where the action's button was, before
// something that cannot be undone: what will happen, a way back, and the
// action again. The caller swaps it in for the button and back. It takes the
// focus to its way back when it opens, since the button that opened it is
// gone, and Escape takes that way back, as it closes any overlay.
export function ConfirmInline({ label, message, confirmLabel, busyLabel, cancelLabel = "Keep", busy = false, destructive = true, autoFocus = true, onConfirm, onCancel, className }: {
  label: string;
  message: string;
  confirmLabel: string;
  busyLabel?: string;
  cancelLabel?: string;
  busy?: boolean;
  destructive?: boolean;
  autoFocus?: boolean;
  onConfirm: () => void;
  onCancel: () => void;
  className?: string;
}) {
  const cancelRef = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    if (autoFocus) cancelRef.current?.focus();
  }, [autoFocus]);
  function keyDown(event: KeyboardEvent) {
    if (event.key !== "Escape" || busy) return;
    event.stopPropagation();
    onCancel();
  }
  return <span data-slot="confirm-inline" role="group" aria-label={label} onKeyDown={keyDown} className={cn("inline-flex flex-wrap items-center justify-end gap-2", className)}>
    {message && <span className="text-sm text-text-secondary">{message}</span>}
    <Button ref={cancelRef} variant="ghost" size="sm" onClick={onCancel} disabled={busy}>{cancelLabel}</Button>
    <Button variant={destructive ? "destructive" : "secondary"} size="sm" onClick={onConfirm} disabled={busy} aria-busy={busy || undefined}>
      {busy && <LoaderCircle className="motion-safe:animate-spin-running" aria-hidden="true" />}
      {busy ? busyLabel || confirmLabel : confirmLabel}
    </Button>
  </span>;
}
