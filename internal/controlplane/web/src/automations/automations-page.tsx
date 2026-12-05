import { useCallback, useEffect, useRef, useState } from "react";
import { Plus } from "lucide-react";
import { Button } from "@/components/ui/button";
import { ErrorBanner } from "@/components/ui/error-banner";
import { api, SignedOutError } from "../api.js";
import { automationPath, onlineHarnessSet } from "../automations.js";
import type { Runner } from "@/gen/jidoka/v1/runners_pb";
import { runningJobs } from "../jobs";
import { createStatusLoader } from "../status-loader.js";
import { AutomationEditorDialog } from "./automation-editor-dialog.jsx";
import { AutomationList } from "./automation-list.jsx";
import { AutomationsEmpty } from "./automations-empty.jsx";
import { AutomationsSkeleton } from "./automations-skeleton.jsx";
import { RunAutomationDialog } from "./run-automation-dialog";
import type { LegacyTicket } from "./ticket-job";

const pollMillis = 2000;

// An automation as /api/v1/automations lists it.
type Automation = { name: string; last_ticket?: LegacyTicket | null; [field: string]: unknown };

// useAutomations is the list, polled while the screen is open. refresh asks
// for it now, and returns when it has arrived.
function useAutomations(onSignedOut?: () => void) {
  const [automations, setAutomations] = useState<Automation[]>([]);
  const [loaded, setLoaded] = useState(false);
  const [loadError, setLoadError] = useState("");
  const [now, setNow] = useState(() => Date.now());
  const onSignedOutRef = useRef(onSignedOut);
  onSignedOutRef.current = onSignedOut;
  const loaderRef = useRef<ReturnType<typeof createStatusLoader> | null>(null);

  useEffect(() => {
    let stopped = false;
    let timer: number | undefined;
    const loader = createStatusLoader({
      request: () => api("/api/v1/automations"),
      apply: result => {
        if (result.kind === "success") {
          setAutomations(Array.isArray(result.status?.automations) ? result.status.automations : []);
          setNow(Date.now());
          setLoadError("");
          setLoaded(true);
        } else if (result.message === new SignedOutError().message) {
          onSignedOutRef.current?.();
        } else {
          setLoadError(result.message);
        }
      },
    });
    loaderRef.current = loader;
    const load = async () => {
      await loader.refresh();
      if (!stopped) timer = window.setTimeout(load, pollMillis);
    };
    load();
    return () => { stopped = true; loader.cancel(); window.clearTimeout(timer); };
  }, []);

  const refresh = useCallback(() => loaderRef.current?.refresh(), []);
  return { automations, loaded, loadError, now, refresh };
}

// AutomationsView is the list of automations and the dialogs that act on one:
// run it, edit it, or create a new one. createOpen opens the editor on a new
// automation, for the page's New automation button.
type AutomationsViewProps = {
  running?: Set<string>;
  runners?: Runner[];
  role?: string;
  onSignedOut?: () => void;
  createOpen?: boolean;
  onCloseCreate?: () => void;
  onOpenCreate?: () => void;
};

export function AutomationsView({ running = new Set(), runners = [], role = "admin", onSignedOut, createOpen = false, onCloseCreate, onOpenCreate }: AutomationsViewProps) {
  const canRun = role !== "viewer";
  const onlineHarnesses = onlineHarnessSet(runners);
  const { automations, loaded, loadError, now, refresh } = useAutomations(onSignedOut);
  const [actionError, setActionError] = useState("");
  const [retrying, setRetrying] = useState(false);
  const [selected, setSelected] = useState<Automation | null>(null);
  const [editing, setEditing] = useState<Automation | null>(null);

  async function retry() {
    setRetrying(true);
    try {
      await refresh();
    } finally {
      setRetrying(false);
    }
  }

  async function deleteAutomation(automation: Automation) {
    setActionError("");
    try {
      await api(automationPath(automation.name), { method: "DELETE" });
      await refresh();
    } catch (failure) {
      if (failure instanceof SignedOutError) onSignedOut?.();
      else setActionError(failure instanceof Error ? failure.message : String(failure));
    }
  }

  // The open run dialog follows the automation's live metadata, such as its
  // last run, without touching what has been typed into it.
  const selectedLive = selected ? automations.find(item => item.name === selected.name) || selected : null;

  return <>
    {loadError && <ErrorBanner message={loadError} onRetry={retry} retrying={retrying} />}
    {actionError && <ErrorBanner message={actionError} />}
    {!loaded && !loadError && <AutomationsSkeleton />}
    {loaded && !loadError && automations.length === 0 && <AutomationsEmpty canRun={canRun} onNew={onOpenCreate} />}
    {loaded && automations.length > 0 && <AutomationList
      automations={automations}
      running={running}
      now={now}
      canRun={canRun}
      onRun={setSelected}
      onEdit={setEditing}
      onDelete={deleteAutomation}
    />}
    {selectedLive && <RunAutomationDialog
      key={selectedLive.name}
      automation={selectedLive}
      running={running}
      onlineHarnesses={onlineHarnesses}
      onClose={() => setSelected(null)}
      onSignedOut={onSignedOut}
    />}
    {(createOpen || editing) && <AutomationEditorDialog
      key={editing ? `edit:${editing.name}` : "new"}
      automation={editing}
      onlineHarnesses={onlineHarnesses}
      onClose={() => { setEditing(null); onCloseCreate?.(); }}
      onSaved={refresh}
      onSignedOut={onSignedOut}
    />}
  </>;
}

// AutomationsPage is every automation the control plane runs, from files in
// the repository and saved in Jidoka, and for anyone who may, the way to make
// one.
export function AutomationsPage({ runners = [], role = "admin", onSignedOut }: { runners?: Runner[]; role?: string; onSignedOut?: () => void }) {
  const canRun = role !== "viewer";
  const [createOpen, setCreateOpen] = useState(false);
  const running = new Set(runningJobs(runners).keys());

  return <div data-page="automations" className="flex flex-col gap-6 px-4 pt-6 pb-12 md:px-8">
    <header className="flex flex-wrap items-center justify-between gap-3">
      <h1 className="text-lg font-semibold text-balance">Automations</h1>
      {canRun && <Button variant="primary" onClick={() => setCreateOpen(true)}><Plus aria-hidden="true" />New automation</Button>}
    </header>
    <AutomationsView
      running={running}
      runners={runners}
      role={role}
      onSignedOut={onSignedOut}
      createOpen={createOpen}
      onOpenCreate={() => setCreateOpen(true)}
      onCloseCreate={() => setCreateOpen(false)}
    />
  </div>;
}
