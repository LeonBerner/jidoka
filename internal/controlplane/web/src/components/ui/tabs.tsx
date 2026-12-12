import type { ComponentProps } from "react";
import * as TabsPrimitive from "@radix-ui/react-tabs";
import { cn, focusRing } from "@/lib/utils";

// Tabs switch between views of one thing. Radix gives them arrow-key movement
// and the tab roles. The current tab is ink and medium weight over a 2px rule.
export const Tabs = TabsPrimitive.Root;

export function TabsList({ className, ...props }: ComponentProps<typeof TabsPrimitive.List>) {
  return <TabsPrimitive.List data-slot="tabs-list" className={cn("flex min-w-0 gap-4 overflow-x-auto border-b border-border-subtle", className)} {...props} />;
}

export function TabsTrigger({ className, ...props }: ComponentProps<typeof TabsPrimitive.Trigger>) {
  return <TabsPrimitive.Trigger
    data-slot="tabs-trigger"
    className={cn(
      "relative -mb-px inline-flex h-(--size-element-md) shrink-0 items-center gap-2 border-b-2 border-transparent text-base text-text-secondary",
      "transition-colors duration-(--duration-fast) ease-standard hover:text-text-primary",
      "data-[state=active]:border-accent data-[state=active]:font-medium data-[state=active]:text-text-primary",
      "disabled:cursor-not-allowed disabled:text-text-tertiary disabled:hover:text-text-tertiary",
      "[&_svg]:size-(--size-icon-md)",
      focusRing,
      className,
    )}
    {...props}
  />;
}

export function TabsContent({ className, ...props }: ComponentProps<typeof TabsPrimitive.Content>) {
  return <TabsPrimitive.Content data-slot="tabs-content" className={cn("pt-4", focusRing, className)} {...props} />;
}
