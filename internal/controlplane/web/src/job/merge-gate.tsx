import React from "react";
import { ShieldAlert, ShieldCheck } from "lucide-react";
import { StatusBadge } from "@/components/ui/badge";
import { Panel, PanelSection } from "@/components/ui/panel";
import type { Job } from "@/gen/jidoka/v1/jobs_pb";
import { mergeGate } from "../jobs";
import { RiskBadge } from "../risk-badge";
import { Linked } from "./linked";

// MergeGatePanel is the merge gate's verdict on the pull request: what it
// decided, how risky it judged the change, and why. Approved is done; held
// for human review waits on a person.
export function MergeGatePanel({ job }: { job: Job }) {
  const gate = mergeGate(job);
  if (!gate) return null;
  const approved = gate.decision?.value === "approve";
  return <Panel
    data-merge-gate
    data-decision={gate.decision?.value || undefined}
    data-risk={gate.risk?.level || undefined}
    title="Merge gate"
    actions={(gate.decision || gate.risk) && <>
      {gate.decision && <StatusBadge data-merge-decision state={approved ? "done" : "attention"} icon={approved ? ShieldCheck : ShieldAlert}>{gate.decision.label}</StatusBadge>}
      <RiskBadge job={job} />
    </>}
  >
    {gate.reason && <PanelSection><p className="max-w-(--size-prose) text-base text-pretty"><Linked text={gate.reason} /></p></PanelSection>}
  </Panel>;
}
