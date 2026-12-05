import { useRef } from "react";
import * as DialogPrimitive from "@radix-ui/react-dialog";
import { X } from "lucide-react";
import { cn, focusRing } from "@/lib/utils";

// Dialog is the last answer, after editing in place: it takes the whole
// screen's attention. Radix traps focus inside it and closes on Escape. Focus
// goes back to whatever had it when the dialog opened: the trigger, or for a
// dialog a screen opens by state, the button that was pressed. Radix itself
// only knows a trigger.
export const Dialog = DialogPrimitive.Root;
export const DialogTrigger = DialogPrimitive.Trigger;
export const DialogClose = DialogPrimitive.Close;

/** @param {{ title: string, description?: string, footer?: import("react").ReactNode, className?: string, children?: import("react").ReactNode, onOpenAutoFocus?: (event: Event) => void, onCloseAutoFocus?: (event: Event) => void, [prop: string]: any }} props */
export function DialogContent({ title, description, footer, className, children, onOpenAutoFocus, onCloseAutoFocus, ...props }) {
  const opener = useRef(null);
  return <DialogPrimitive.Portal>
    <DialogPrimitive.Overlay data-slot="dialog-overlay" className="fixed inset-0 z-50 bg-(--color-scrim)" />
    <DialogPrimitive.Content
      data-slot="dialog"
      className={cn(
        "fixed top-1/2 left-1/2 z-50 flex max-h-[calc(100dvh-var(--spacing-8))] w-[calc(100vw-var(--spacing-8))] max-w-(--size-dialog) -translate-x-1/2 -translate-y-1/2 flex-col",
        "rounded-container border border-border-subtle bg-background-overlay font-sans text-base text-text-primary shadow-(--shadow-med)",
        "focus:outline-none",
        className,
      )}
      onOpenAutoFocus={event => {
        opener.current = document.activeElement;
        onOpenAutoFocus?.(event);
      }}
      onCloseAutoFocus={event => {
        onCloseAutoFocus?.(event);
        // Safari focuses no button on a click, so the opener can be the body.
        // Radix then gives focus to the trigger, if there is one.
        if (event.defaultPrevented || !opener.current?.isConnected || opener.current === document.body) return;
        event.preventDefault();
        opener.current.focus();
      }}
      {...props}
    >
      <header className="flex items-start justify-between gap-3 px-4 pt-4">
        <div className="flex flex-col gap-1">
          <DialogPrimitive.Title className="text-md font-semibold text-balance">{title}</DialogPrimitive.Title>
          {description
            ? <DialogPrimitive.Description className="text-sm text-text-secondary">{description}</DialogPrimitive.Description>
            : <DialogPrimitive.Description className="sr-only">{title}</DialogPrimitive.Description>}
        </div>
        <DialogPrimitive.Close data-slot="dialog-close" aria-label="Close" className={cn("inline-flex size-(--size-element-sm) shrink-0 items-center justify-center rounded-element text-text-secondary hover:bg-background-hover hover:text-text-primary", focusRing)}>
          <X className="size-(--size-icon-md)" aria-hidden="true" />
        </DialogPrimitive.Close>
      </header>
      <div className="min-h-0 overflow-auto px-4 py-4">{children}</div>
      {footer && <footer className="flex flex-wrap items-center justify-end gap-2 border-t border-border-subtle px-4 py-3">{footer}</footer>}
    </DialogPrimitive.Content>
  </DialogPrimitive.Portal>;
}
