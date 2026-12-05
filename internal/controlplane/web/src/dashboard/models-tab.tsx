import { useState } from "react";
import { SegmentedControl } from "@/components/ui/segmented-control";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow, TableRowHead } from "@/components/ui/table";
import { Code } from "@/components/ui/code";
import { formatCount, formatMedianCost, formatMillis, formatPercent, formatRatio, formatTokens, plural, type StatsView } from "../dashboard";
import { ChartFrame } from "./chart-frame";
import { ModelName, Rate, SpendCell } from "./figures";

const num = "text-right";
const groupings = [{ value: "all", label: "All steps" }, { value: "step", label: "By step" }];

// ModelsTab compares harnesses and models side by side: how often each
// passed and merged, how long it took, what it cost. By step splits each
// model by the step it ran, and a step can be picked out.
export function ModelsTab({ stats, loading }: { stats: StatsView | null; loading: boolean }) {
  const [grouping, setGrouping] = useState("all");
  const [stepFilter, setStepFilter] = useState("");
  const byStep = grouping === "step";
  const modelSteps = stats?.modelSteps || [];
  const stepNames = [...new Set(modelSteps.map(row => row.step).filter(Boolean))];
  const activeStep = stepNames.includes(stepFilter) ? stepFilter : "";
  const allRows = byStep ? modelSteps : (stats?.models || []);
  const rows = byStep && activeStep ? allRows.filter(row => row.step === activeStep) : allRows;
  const hasUnknown = rows.some(row => row.costUnknown > 0);
  const title = "Harness & model comparison";

  return <ChartFrame id="models-heading" title={title} kind="table" days={stats?.days} repo={stats?.repository} loading={loading} empty={!rows.length && "model steps"}
    actions={<SegmentedControl label="Group models by" options={groupings} value={grouping} onChange={setGrouping} />}
    note={byStep && stepNames.length > 1 && <SegmentedControl label="Filter by step" value={activeStep}
      options={[{ value: "", label: "All steps" }, ...stepNames.map(step => ({ value: step, label: step, mono: true }))]}
      onChange={step => setStepFilter(step === activeStep ? "" : step)} />}>
    <Table flush label={title}>
      <TableHeader className="static">
        <TableRow>
          {byStep && <TableHead>Step</TableHead>}
          <TableHead data-model-name>Harness &amp; model</TableHead>
          <TableHead className={num}>Runs / steps</TableHead>
          <TableHead className={num}>Pass rate</TableHead>
          <TableHead className={num}>Merge rate</TableHead>
          <TableHead className={num}>Median duration</TableHead>
          <TableHead className={num}>Median cost</TableHead>
          <TableHead className={num}>Total spend</TableHead>
          <TableHead className={num}>Tokens</TableHead>
          <TableHead className={num}>Touches per PR</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {rows.map(row => <TableRow key={`${row.step || ""}:${row.harness}:${row.model}`}>
          {byStep && <TableCell><Code>{row.step}</Code></TableCell>}
          <TableRowHead className="py-1"><ModelName entry={row} /></TableRowHead>
          <TableCell className={num}>{formatCount(row.runs)} / {formatCount(row.steps)}</TableCell>
          <TableCell className={num}><Rate rate={row.passRate} title={`${formatCount(row.passed)} passed, ${formatCount(row.failed)} failed`} /></TableCell>
          <TableCell className={num}><Rate rate={row.mergeRate} title={row.openedPullRequests ? `${formatCount(row.mergedPullRequests)} of ${plural(row.openedPullRequests, "opened PR")} merged` : undefined} /></TableCell>
          <TableCell className={num}>{formatMillis(row.stepTime?.median)}</TableCell>
          <TableCell className={num}>{formatMedianCost(row)}</TableCell>
          <TableCell className={num}><SpendCell entry={row} unit="step" /></TableCell>
          <TableCell className={num}>{formatTokens(row.tokens)}</TableCell>
          <TableCell className={num}>
            <span className="inline-flex flex-col items-end">
              <span>{formatRatio(row.touchesPerPullRequest)}</span>
              {row.reworkRate !== undefined && Number.isFinite(row.reworkRate) && <span className="text-xs text-text-tertiary">{formatPercent(row.reworkRate)} rework</span>}
            </span>
          </TableCell>
        </TableRow>)}
      </TableBody>
    </Table>
    {hasUnknown && <p className="border-t border-border-subtle px-4 py-3 text-xs text-text-tertiary">Some harnesses do not report USD cost. Their steps show token counts and are marked unreported instead of $0.00.</p>}
  </ChartFrame>;
}
