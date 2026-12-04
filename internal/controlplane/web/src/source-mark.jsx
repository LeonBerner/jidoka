import React from "react";
import { Anvil, CalendarClock, CircleDot, Globe, MessageSquare, SquareKanban, Terminal, Ticket, Webhook, Zap } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { cn } from "@/lib/utils";
import { sourceLabel } from "./jobs.js";

// One icon for each place a job can come from. A tracker added later gets the
// generic mark until it has its own.
const icons = {
  web: Globe,
  api: Terminal,
  schedule: CalendarClock,
  trigger: Zap,
  linear: SquareKanban,
  jira: Ticket,
  github: CircleDot,
  forgejo: Anvil,
  slack: MessageSquare,
};

export function SourceIcon({ source, className }) {
  const Icon = icons[source] || Webhook;
  return <Icon className={className} aria-hidden="true" />;
}

// Source is a job's source as a neutral badge of an icon and its name. With a
// link it opens the original issue or message. A compact one shows the icon
// alone and keeps the name for screen readers and the tooltip.
export function Source({ source, href, compact = false, className }) {
  return <Badge className={cn("source", className)} href={href} title={compact ? sourceLabel(source) : undefined} data-source={source}>
    <SourceIcon source={source} />
    <span className={compact ? "sr-only" : undefined}>{sourceLabel(source)}</span>
  </Badge>;
}
