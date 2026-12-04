import React from "react";
import { Badge, StatusBadge } from "@/components/ui/badge";
import { mergeGateRisk } from "./jobs.js";

// RiskBadge is the merge gate's risk level. Low and medium need no one, so
// they are neutral; high holds the merge for a person, so it is attention.
// Jobs without a merge-gate risk show nothing.
export function RiskBadge({ ticket }) {
  const risk = mergeGateRisk(ticket);
  if (!risk) return null;
  const reason = typeof ticket?.merge_gate_reason === "string" ? ticket.merge_gate_reason.trim() : "";
  const props = {
    className: "risk-badge",
    "data-risk": risk.level,
    title: reason ? `Merge gate (${risk.label} risk): ${reason}` : `Merge gate: ${risk.label} risk`,
    "aria-label": `Risk: ${risk.label}`,
  };
  if (risk.level === "high") return <StatusBadge state="attention" {...props}>{risk.label}</StatusBadge>;
  return <Badge {...props}>{risk.label}</Badge>;
}
