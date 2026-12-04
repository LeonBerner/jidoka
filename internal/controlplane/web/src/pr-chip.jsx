import React from "react";
import { GitMerge, GitPullRequest, GitPullRequestClosed } from "lucide-react";
import { Badge, StatusBadge } from "@/components/ui/badge";
import { prChip } from "./jobs.js";

// PRChip is a job's pull request as a badge that links to it on its forge. An
// open one is neutral; merged is done, closed unmerged is cancelled.
const states = {
  open: { icon: GitPullRequest },
  merged: { icon: GitMerge, andon: "done" },
  closed: { icon: GitPullRequestClosed, andon: "cancelled" },
};

export function PRChip({ ticket }) {
  const chip = prChip(ticket);
  if (!chip) return null;
  const { icon: Icon, andon } = states[chip.state] || states.open;
  const props = {
    className: "pr-chip",
    "data-state": chip.state || undefined,
    href: chip.href,
    "aria-label": `Pull request #${chip.number}${chip.label ? `, ${chip.label.toLowerCase()}` : ""}`,
  };
  const words = <><span className="tabular-nums">#{chip.number}</span>{chip.label && <span className="pr-chip-state font-normal">{chip.label}</span>}</>;
  if (andon) return <StatusBadge state={andon} icon={Icon} {...props}>{words}</StatusBadge>;
  return <Badge {...props}><Icon aria-hidden="true" />{words}</Badge>;
}
