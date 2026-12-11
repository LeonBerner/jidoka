import { useState, type ReactNode } from "react";
import { Plus, X } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { SegmentedControl } from "@/components/ui/segmented-control";
import type { Tab } from "./list";

type JobViewsProps = {
  tabs: Tab[];
  current: string;
  onChoose: (id: string) => void;
  // suggested is the name Save view offers. It is empty when there is nothing
  // to save: no filter is set, or a saved view already shows this list.
  suggested: string;
  onSave: (label: string) => void;
  onRemove?: () => void;
  children?: ReactNode;
};

// JobViews is the row of views across the top of the list, each counting the
// jobs it would show, and the way to keep the filters set as a view of their
// own or to remove the saved view on show.
export function JobViews({ tabs, current, onChoose, suggested, onSave, onRemove, children }: JobViewsProps) {
  const [naming, setNaming] = useState<string | null>(null);
  const name = naming?.trim() ?? "";

  function save() {
    if (!name) return;
    onSave(name);
    setNaming(null);
  }

  return <div data-job-views className="flex min-w-0 flex-wrap items-center gap-2 border-b border-border-subtle px-4 py-2">
    <SegmentedControl label="Views" options={tabs.map(({ id, label, count }) => ({ value: id, label, count }))} value={current} onChange={onChoose} />
    <div className="ml-auto flex min-w-0 flex-wrap items-center gap-2">
      {naming !== null
        ? <form className="flex min-w-0 items-center gap-2" onSubmit={event => { event.preventDefault(); save(); }}>
          <Input
            aria-label="View name"
            value={naming}
            autoFocus
            onChange={event => setNaming(event.target.value)}
            onKeyDown={event => { if (event.key === "Escape") setNaming(null); }}
            className="h-(--size-element-sm) w-48 text-sm"
          />
          <Button size="sm" type="submit" disabled={!name}>Save view</Button>
          <Button size="sm" variant="ghost" onClick={() => setNaming(null)}>Cancel</Button>
        </form>
        : onRemove
          ? <Button size="sm" variant="ghost" onClick={onRemove}><X aria-hidden="true" />Remove view</Button>
          : suggested && <Button size="sm" variant="ghost" onClick={() => setNaming(suggested)}><Plus aria-hidden="true" />Save view</Button>}
      {children}
    </div>
  </div>;
}
