import React from "react";
import { ShieldAlert, ShieldCheck } from "lucide-react";
import { StatusBadge } from "@/components/ui/badge";
import { Panel, PanelSection } from "@/components/ui/panel";
import { mergeGate } from "../jobs.js";
import { RiskBadge } from "../risk-badge.jsx";
import { Linked } from "./linked.jsx";

// MergeGatePanel is the merge gate's verdict on the pull request: what it
// decided, how risky it judged the change, and why. Approved is done; held
// for human review waits on a person.
export function MergeGatePanel({ ticket }) {
  const gate = mergeGate(ticket);
  if (!gate) return null;
  const approved = gate.decision?.value === "approve";
  return <Panel
    data-merge-gate
    data-decision={gate.decision?.value || undefined}
    data-risk={gate.risk?.level || undefined}
    title="Merge gate"
    actions={(gate.decision || gate.risk) && <>
      {gate.decision && <StatusBadge data-merge-decision state={approved ? "done" : "attention"} icon={approved ? ShieldCheck : ShieldAlert}>{gate.decision.label}</StatusBadge>}
      <RiskBadge ticket={ticket} />
    </>}
  >
    {gate.reason && <PanelSection><p className="max-w-(--size-prose) text-base text-pretty"><Linked text={gate.reason} /></p></PanelSection>}
  </Panel>;
}
