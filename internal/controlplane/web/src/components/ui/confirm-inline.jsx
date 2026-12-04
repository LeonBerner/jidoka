import { LoaderCircle } from "lucide-react";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";

// ConfirmInline asks in place, where the action's button was, before
// something that cannot be undone: what will happen, a way back, and the
// action again. The caller swaps it in for the button and back.
export function ConfirmInline({ label, message, confirmLabel, busyLabel, cancelLabel = "Keep", busy = false, destructive = true, onConfirm, onCancel, className }) {
  return <span data-slot="confirm-inline" role="group" aria-label={label} className={cn("inline-flex flex-wrap items-center justify-end gap-2", className)}>
    {message && <span className="text-sm text-text-secondary">{message}</span>}
    <Button variant="ghost" size="sm" onClick={onCancel} disabled={busy}>{cancelLabel}</Button>
    <Button variant={destructive ? "destructive" : "secondary"} size="sm" onClick={onConfirm} disabled={busy} aria-busy={busy || undefined}>
      {busy && <LoaderCircle className="motion-safe:animate-spin-running" aria-hidden="true" />}
      {busy ? busyLabel || confirmLabel : confirmLabel}
    </Button>
  </span>;
}
