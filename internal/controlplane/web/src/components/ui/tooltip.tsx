import type { ComponentProps, ReactElement, ReactNode } from "react";
import * as TooltipPrimitive from "@radix-ui/react-tooltip";

// Tooltip names what its child does. It opens on hover and on keyboard focus,
// and never holds anything a person must read to finish a task. Offsets are
// the spacing steps in px, the unit Radix takes.
export function Tooltip({ content, side = "top", children }: { content?: ReactNode; side?: ComponentProps<typeof TooltipPrimitive.Content>["side"]; children: ReactElement }) {
  if (!content) return children;
  return <TooltipPrimitive.Provider delayDuration={400} skipDelayDuration={200}>
    <TooltipPrimitive.Root>
      <TooltipPrimitive.Trigger asChild>{children}</TooltipPrimitive.Trigger>
      <TooltipPrimitive.Portal>
        <TooltipPrimitive.Content
          data-slot="tooltip"
          side={side}
          sideOffset={4}
          collisionPadding={8}
          className="z-50 max-w-(--size-tooltip) rounded-element border border-border-subtle bg-background-overlay px-2 py-1 font-sans text-xs text-text-primary shadow-(--shadow-med)"
        >
          {content}
        </TooltipPrimitive.Content>
      </TooltipPrimitive.Portal>
    </TooltipPrimitive.Root>
  </TooltipPrimitive.Provider>;
}
