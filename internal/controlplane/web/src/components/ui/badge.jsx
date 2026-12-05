import { cva } from "class-variance-authority";
import { cn, focusRing } from "@/lib/utils";
import { andon } from "@/components/ui/status";

// A badge is a 2px tag of an icon and a few words. The neutral badge is for
// anything that is not a state: a role, "Default", a harness, a source.
const badgeVariants = cva(
  cn(
    "inline-flex h-5 max-w-full min-w-0 shrink-0 items-center gap-1 rounded-inner px-2 text-xs font-medium whitespace-nowrap",
    "[&_svg]:size-(--size-icon-sm) [&_svg]:shrink-0",
    focusRing,
  ),
  {
    variants: {
      state: {
        neutral: "bg-background-hover text-text-secondary",
        stopped: "bg-(--status-stopped-tint) text-(--status-stopped-fg)",
        attention: "bg-(--status-attention-tint) text-(--status-attention-fg)",
        running: "bg-(--status-running-tint) text-(--status-running-fg)",
        queued: "bg-(--status-queued-tint) text-(--status-queued-fg)",
        done: "bg-(--status-done-tint) text-(--status-done-fg)",
        cancelled: "bg-(--status-cancelled-tint) text-(--status-cancelled-fg)",
      },
    },
    defaultVariants: { state: "neutral" },
  },
);

// A badge with an href is a link: it opens in a new tab and underlines on
// hover.
function Tag({ href, slot, className, ...props }) {
  if (href) return <a data-slot={slot} href={href} target="_blank" rel="noreferrer" className={cn("underline-offset-2 hover:underline", className)} {...props} />;
  return <span data-slot={slot} className={className} {...props} />;
}

/** @param {{ className?: string, [prop: string]: any }} props */
export function Badge({ className, ...props }) {
  return <Tag slot="badge" className={cn(badgeVariants({ state: "neutral" }), className)} {...props} />;
}

// StatusBadge is a state: its icon, its word and its colour, never the colour
// alone. icon and children replace the state's own, as a merged pull request
// shows git-merge and "Merged" in the done colour.
/** @param {{ state: string, icon?: any, children?: import("react").ReactNode, className?: string, [prop: string]: any }} props */
export function StatusBadge({ state, icon, children, className, ...props }) {
  const known = andon[state] ? state : "queued";
  const meaning = andon[known];
  const Icon = icon || meaning.icon;
  const spins = meaning.spins && !icon;
  return <Tag slot="status-badge" data-andon={known} className={cn(badgeVariants({ state: known }), className)} {...props}>
    <Icon aria-hidden="true" className={cn(spins && "motion-safe:animate-spin-running")} />
    {children ?? meaning.label}
  </Tag>;
}
