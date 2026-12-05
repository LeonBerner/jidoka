import { andon } from "@/components/ui/status";
import { cn } from "@/lib/utils";

// Banner is a notice about the whole screen, on the tint of the state it
// reports: a title that says what is wrong, then what to do. It is for the
// line stopping (attention: a person must act), never for news. A failed load
// is an ErrorBanner. Its role is status, so a screen reader hears it once
// when it appears without losing its place. Its words take the width the
// action leaves, so a field in them can fill the banner.
/** @param {{ state?: string, title: string, action?: import("react").ReactNode, className?: string, children?: import("react").ReactNode, [prop: string]: any }} props */
export function Banner({ state = "attention", title, action, className, children, ...props }) {
  const known = andon[state] ? state : "attention";
  const Icon = andon[known].icon;
  return <div data-slot="banner" data-andon={known} role="status" className={cn(
    "flex flex-wrap items-center justify-between gap-3 rounded-container px-4 py-3 text-base",
    known === "attention" && "bg-(--status-attention-tint) text-(--status-attention-fg)",
    known === "stopped" && "bg-(--status-stopped-tint) text-(--status-stopped-fg)",
    known === "running" && "bg-(--status-running-tint) text-(--status-running-fg)",
    known === "queued" && "bg-(--status-queued-tint) text-(--status-queued-fg)",
    known === "done" && "bg-(--status-done-tint) text-(--status-done-fg)",
    known === "cancelled" && "bg-(--status-cancelled-tint) text-(--status-cancelled-fg)",
    className,
  )} {...props}>
    <div className="flex min-w-0 grow items-start gap-2">
      <span className="flex h-5 shrink-0 items-center"><Icon className="size-(--size-icon-md)" aria-hidden="true" /></span>
      <div className="flex min-w-0 grow flex-col gap-1 text-pretty">
        <p className="font-semibold text-balance">{title}</p>
        {children && <div className="flex flex-col gap-1 [&_code]:bg-transparent [&_code]:px-0 [&_code]:text-current">{children}</div>}
      </div>
    </div>
    {action && <div className="flex shrink-0 items-center gap-2">{action}</div>}
  </div>;
}
