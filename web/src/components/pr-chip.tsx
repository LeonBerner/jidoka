import { GitMerge, GitPullRequest, GitPullRequestClosed } from "lucide-react";
import { Badge, StatusBadge } from "@/components/ui/badge";
import type { Job } from "@/gen/jidoka/v1/jobs_pb";
import { prChip } from "@/shared/jobs";

const states: Record<string, { icon: typeof GitPullRequest; andon?: "done" | "cancelled" }> = {
  open: { icon: GitPullRequest },
  merged: { icon: GitMerge, andon: "done" },
  closed: { icon: GitPullRequestClosed, andon: "cancelled" },
};

export function PRChip({ job }: { job: Pick<Job, "pullRequest"> | undefined }) {
  const chip = prChip(job);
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
