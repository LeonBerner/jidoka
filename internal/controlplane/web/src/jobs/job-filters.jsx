import React from "react";
import { SegmentedControl } from "@/components/ui/segmented-control";
import { Select } from "@/components/ui/select";
import { Toolbar } from "@/components/ui/toolbar";
import { orderSources, quickFilters, sourceLabel } from "../jobs.js";

// JobFilters is the one toolbar above the jobs: the quick filters by state,
// each counting the jobs it would show, then the filter by source. Choosing
// the pressed filter again clears it.
export function JobFilters({ counts, sources, source, quick, onSource, onQuick }) {
  const options = orderSources(source ? [...sources, source] : sources);
  const quickOptions = [
    { value: "", label: "All" },
    ...quickFilters.map(({ key, label }) => ({ value: key, label, count: counts[key] ?? 0 })),
  ];
  return <Toolbar label="Filter jobs">
    <SegmentedControl label="Show jobs that are" options={quickOptions} value={quick} onChange={next => onQuick(next === quick ? "" : next)} />
    <Select className="sm:w-48" value={source} onChange={event => onSource(event.target.value)} aria-label="Source">
      <option value="">All sources</option>
      {options.map(name => <option key={name} value={name}>{sourceLabel(name)}</option>)}
    </Select>
  </Toolbar>;
}
