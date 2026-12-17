import type { LucideIcon } from "lucide-react";
import { Anvil, CalendarClock, CircleDot, FlaskConical, Globe, MessageSquare, SquareKanban, Terminal, Ticket, Webhook, Zap } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { cn } from "@/lib/utils";
import { sourceLabel } from "./jobs";

// A tracker added later gets the generic mark until it has its own.
const icons: Record<string, LucideIcon> = {
  web: Globe,
  api: Terminal,
  schedule: CalendarClock,
  trigger: Zap,
  eval: FlaskConical,
  linear: SquareKanban,
  jira: Ticket,
  github: CircleDot,
  forgejo: Anvil,
  slack: MessageSquare,
};

export function SourceIcon({ source, className }: { source: string; className?: string }) {
  const Icon = icons[source] || Webhook;
  return <Icon className={className} aria-hidden="true" />;
}

export function Source({ source, href, compact = false, className }: { source: string; href?: string; compact?: boolean; className?: string }) {
  return <Badge className={cn("source", className)} href={href} title={compact ? sourceLabel(source) : undefined} data-source={source}>
    <SourceIcon source={source} />
    <span className={compact ? "sr-only" : undefined}>{sourceLabel(source)}</span>
  </Badge>;
}
