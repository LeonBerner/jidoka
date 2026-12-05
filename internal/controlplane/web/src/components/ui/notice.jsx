import { cn } from "@/lib/utils";
import { andon } from "@/components/ui/status";

// Notice is a line of news about the page that does not stop it: what is so,
// and what follows from it. It takes the colours and icon of the state it is
// about (a job that will wait is queued), and speaks politely. A failure is an
// ErrorBanner instead.
/** @param {{ state?: string, className?: string, children?: import("react").ReactNode, [prop: string]: any }} props */
export function Notice({ state = "queued", className, children, ...props }) {
  const known = andon[state] ? state : "queued";
  const { icon: Icon, spins } = andon[known];
  return <div data-slot="notice" data-andon={known} role="status" className={cn(
    "flex min-w-0 items-start gap-2 rounded-container px-4 py-3 text-base text-pretty",
    noticeTones[known],
    "[&_a]:underline [&_a]:underline-offset-2",
    className,
  )} {...props}>
    <span className="flex h-5 shrink-0 items-center"><Icon className={cn("size-(--size-icon-md)", spins && "motion-safe:animate-spin-running")} aria-hidden="true" /></span>
    <div className="min-w-0">{children}</div>
  </div>;
}

const noticeTones = {
  stopped: "bg-(--status-stopped-tint) text-(--status-stopped-fg)",
  attention: "bg-(--status-attention-tint) text-(--status-attention-fg)",
  running: "bg-(--status-running-tint) text-(--status-running-fg)",
  queued: "bg-(--status-queued-tint) text-(--status-queued-fg)",
  done: "bg-(--status-done-tint) text-(--status-done-fg)",
  cancelled: "bg-(--status-cancelled-tint) text-(--status-cancelled-fg)",
};
