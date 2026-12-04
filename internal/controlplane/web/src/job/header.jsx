import React from "react";
import { ArrowLeft } from "lucide-react";
import { StatusBadge } from "@/components/ui/badge";
import { Code } from "@/components/ui/code";
import { CopyButton } from "@/components/ui/copy-button";
import { cn, focusRing } from "@/lib/utils";
import { jobAndon } from "./states.js";

// BackToJobs is the way back to the list, above every state of the page.
export function BackToJobs() {
  return <a href="#/jobs" className={cn("inline-flex w-fit items-center gap-1 rounded-element text-sm text-text-secondary hover:text-text-primary", "[&_svg]:size-(--size-icon-sm)", focusRing)}>
    <ArrowLeft aria-hidden="true" />Jobs
  </a>;
}

// JobHeader is the job's title, its ID to copy, its state and what a person
// may do to it. The state badge leads the actions, so a stopped job says so
// beside its title.
export function JobHeader({ ticket, state, children }) {
  const { state: andon, label, icon } = jobAndon(state, ticket);
  return <header data-job-head className="flex min-w-0 flex-col gap-3 md:flex-row md:items-start md:justify-between md:gap-6">
    <div className="flex min-w-0 flex-col gap-1">
      <h1 className="text-xl font-semibold text-balance break-words text-text-primary">{ticket.title || ticket.id}</h1>
      {ticket.id && <p data-job-id className="flex items-center gap-1 text-sm text-text-secondary">
        <Code>{ticket.id}</Code>
        <CopyButton key={ticket.id} value={ticket.id} label={`Copy job ID ${ticket.id}`} />
      </p>}
    </div>
    <div data-job-actions className="flex min-w-0 shrink-0 flex-wrap items-center gap-2 md:justify-end">
      <StatusBadge state={andon} icon={icon}>{label}</StatusBadge>
      {children}
    </div>
  </header>;
}
