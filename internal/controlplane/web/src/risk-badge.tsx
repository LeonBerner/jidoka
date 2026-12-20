import { Badge, StatusBadge } from "@/components/ui/badge";
import type { Job } from "@/gen/jidoka/v1/jobs_pb";
import { mergeGateRisk } from "./jobs";

// Low and medium need no one, so they are neutral. High holds the merge for a
// person, so it is attention.
export function RiskBadge({ job }: { job: Job | undefined }) {
  const risk = mergeGateRisk(job);
  if (!risk) return null;
  const reason = job?.mergeGate?.reason.trim() ?? "";
  const props = {
    className: "risk-badge",
    "data-risk": risk.level,
    title: reason ? `Merge gate (${risk.label} risk): ${reason}` : `Merge gate: ${risk.label} risk`,
    "aria-label": `Risk: ${risk.label}`,
  };
  if (risk.level === "high") return <StatusBadge state="attention" {...props}>{risk.label}</StatusBadge>;
  return <Badge {...props}>{risk.label}</Badge>;
}
