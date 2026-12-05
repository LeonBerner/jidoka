// The columns of the automations table, and from which width each shows. The
// list, its rows and its skeleton all read this, so they line up. Under a
// tablet's width the table gives way to a stack of rows.
type Column = { key: string; label: string; className: string; hiddenLabel?: boolean };

export const columns: Column[] = [
  { key: "name", label: "Automation", className: "w-full min-w-40" },
  { key: "repo", label: "Repository", className: "whitespace-nowrap text-text-secondary max-lg:hidden" },
  { key: "pipeline", label: "Pipeline", className: "whitespace-nowrap text-text-secondary max-xl:hidden" },
  { key: "schedule", label: "Schedule", className: "whitespace-nowrap" },
  { key: "due", label: "Next due", className: "text-text-secondary max-xl:hidden" },
  { key: "last", label: "Last run", className: "whitespace-nowrap" },
  { key: "actions", label: "Actions", className: "text-right whitespace-nowrap", hiddenLabel: true },
];

export const columnClass: Record<string, string> = Object.fromEntries(columns.map(item => [item.key, item.className]));

// rowClass lets a row grow to its lines, since a schedule and a last run take
// two or three, and holds every row to at least the default height.
export const rowClass = "h-auto min-h-(--size-row-default) [&>td]:py-2";
