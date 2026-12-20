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

export const rowClass = "h-auto min-h-(--size-row-default) [&>td]:py-2";
