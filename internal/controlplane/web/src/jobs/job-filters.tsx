import { ChevronDown, CornerDownLeft } from "lucide-react";
import { Button } from "@/components/ui/button";
import type { Job } from "@/gen/jidoka/v1/jobs_pb";
import { cn, pressable } from "@/lib/utils";
import { Kbd } from "../app-shell";
import { facetOptions, facets, hasFilters, type FacetId, type Filters, type Option } from "./list";

// The chip draws the select's focus ring, since the select itself is not seen.
const chipRing = "has-focus-visible:outline-2 has-focus-visible:outline-offset-2 has-focus-visible:outline-solid has-focus-visible:outline-(color:--focus-outline-color)";

// FilterChip is one filter: the facet's name, and the value it keeps once one
// is chosen. It is the browser's own select laid over the chip, so it keeps
// the platform's keyboard, menu and screen reader behaviour.
function FilterChip({ id, label, any, options, value, onChange }: { id: FacetId; label: string; any: string; options: Option[]; value: string; onChange: (value: string) => void }) {
  const chosen = options.find(option => option.value === value);
  return <label data-filter={id} data-chosen={value ? "true" : undefined} className={cn(
    "relative inline-flex h-(--size-element-sm) max-w-full min-w-0 items-center gap-1 rounded-element border px-2 text-sm whitespace-nowrap",
    value ? "border-border-control bg-background-hover text-text-primary" : "border-dashed border-border-strong text-text-secondary hover:text-text-primary",
    "has-disabled:text-text-tertiary has-disabled:hover:text-text-tertiary",
    pressable,
    chipRing,
  )}>
    <span aria-hidden="true" className="min-w-0 truncate">{label}{chosen && <span className="font-medium">: {chosen.label}</span>}</span>
    <ChevronDown aria-hidden="true" className="size-(--size-icon-sm) shrink-0" />
    <select aria-label={label} value={value} disabled={options.length === 0} onChange={event => onChange(event.target.value)} className="absolute inset-0 cursor-pointer appearance-none opacity-0 disabled:cursor-not-allowed">
      <option value="">{any}</option>
      {options.map(option => <option key={option.value} value={option.value}>{option.label}</option>)}
    </select>
  </label>;
}

// JobFilters is the row of filters under the views, one chip for each facet,
// offering the values the jobs have. A facet no job has a value for cannot be
// chosen.
export function JobFilters({ jobs, filters, onChange }: { jobs: Job[]; filters: Filters; onChange: (filters: Filters) => void }) {
  return <div data-job-filters role="group" aria-label="Filters" className="flex min-w-0 flex-wrap items-center gap-2 border-b border-border-subtle px-4 py-2">
    {facets.map(({ id, label, any }) => <FilterChip
      key={id}
      id={id}
      label={label}
      any={any}
      options={facetOptions(jobs, id, filters[id])}
      value={filters[id] ?? ""}
      onChange={value => onChange({ ...filters, [id]: value || undefined })}
    />)}
    {hasFilters(filters) && <Button size="sm" variant="ghost" onClick={() => onChange({})}>Clear filters</Button>}
    <p data-job-keys className="ml-auto flex items-center gap-3 text-xs text-text-tertiary max-md:hidden">
      <span className="flex items-center gap-1"><Kbd>J</Kbd><Kbd>K</Kbd>to move</span>
      <span className="flex items-center gap-1"><Kbd><CornerDownLeft className="size-3" aria-label="Enter" /></Kbd>to open</span>
    </p>
  </div>;
}
