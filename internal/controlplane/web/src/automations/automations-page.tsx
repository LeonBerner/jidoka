import { useState } from "react";
import { useQuery } from "@connectrpc/connect-query";
import { Plus } from "lucide-react";
import { Button } from "@/components/ui/button";
import { ErrorBanner } from "@/components/ui/error-banner";
import { AutomationService, type Automation } from "@/gen/jidoka/v1/automations_pb";
import type { Runner } from "@/gen/jidoka/v1/runners_pb";
import { UserRole } from "@/gen/jidoka/v1/identity_pb";
import { onlineHarnessSet } from "../automations";
import { FactoryChanges } from "../factory/factory-changes";
import { errorText, pollEvery, useRetry, useWrite } from "../query";
import { AutomationEditorDialog } from "./automation-editor-dialog";
import { AutomationList } from "./automation-list";
import { AutomationsEmpty } from "./automations-empty";
import { AutomationsSkeleton } from "./automations-skeleton";
import { RunAutomationDialog } from "./run-automation-dialog";

const pollMillis = 2000;

// useAutomations is the list, polled while the screen is open. now is when the
// list last arrived, which the relative times in it are read against.
function useAutomations() {
  const list = useQuery(AutomationService.method.listAutomations, {}, { refetchInterval: pollEvery(pollMillis) });
  const { retry, retrying } = useRetry(list.refetch);
  return { automations: list.data?.automations ?? [], loaded: list.data !== undefined, loadError: errorText(list.error), now: list.dataUpdatedAt, retry, retrying };
}

// AutomationsView is the list of automations and the dialogs that act on one:
// run it, edit it, or create a new one. createOpen opens the editor on a new
// automation, for the page's New automation button.
type AutomationsViewProps = {
  runners?: Runner[];
  role?: UserRole;
  createOpen?: boolean;
  onCloseCreate?: () => void;
  onOpenCreate?: () => void;
};

export function AutomationsView({ runners = [], role = UserRole.ADMIN, createOpen = false, onCloseCreate, onOpenCreate }: AutomationsViewProps) {
  const canRun = role !== UserRole.VIEWER;
  const onlineHarnesses = onlineHarnessSet(runners);
  const { automations, loaded, loadError, now, retry, retrying } = useAutomations();
  const [actionError, setActionError] = useState("");
  const [selected, setSelected] = useState<Automation | null>(null);
  const [editing, setEditing] = useState<Automation | null>(null);
  // A deleted automation leaves the list once the list has been asked again.
  const removeAutomation = useWrite(AutomationService.method.deleteAutomation);

  async function deleteAutomation(automation: Automation) {
    setActionError("");
    try {
      await removeAutomation.mutateAsync({ name: automation.name });
    } catch (failure) {
      setActionError(errorText(failure));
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
      now={now}
      canRun={canRun}
      onRun={setSelected}
      onEdit={setEditing}
      onDelete={deleteAutomation}
    />}
    {selectedLive && <RunAutomationDialog
      key={selectedLive.name}
      automation={selectedLive}
      onlineHarnesses={onlineHarnesses}
      onClose={() => setSelected(null)}
    />}
    {(createOpen || editing) && <AutomationEditorDialog
      key={editing ? `edit:${editing.name}` : "new"}
      automation={editing}
      onlineHarnesses={onlineHarnesses}
      onClose={() => { setEditing(null); onCloseCreate?.(); }}
    />}
  </>;
}

// AutomationsPage is every automation the control plane runs, from files in
// the repository and saved in Jidoka, and for anyone who may, the way to make
// one.
export function AutomationsPage({ runners = [], role = UserRole.ADMIN }: { runners?: Runner[]; role?: UserRole }) {
  const canRun = role !== UserRole.VIEWER;
  const [createOpen, setCreateOpen] = useState(false);

  return <div data-page="automations" className="flex flex-col gap-6 px-4 pt-6 pb-12 md:px-8">
    <header className="flex flex-wrap items-center justify-between gap-3">
      <h1 className="text-lg font-medium text-balance">Automations</h1>
      {canRun && <Button variant="primary" onClick={() => setCreateOpen(true)}><Plus aria-hidden="true" />New automation</Button>}
    </header>
    <FactoryChanges role={role} />
    <AutomationsView
      runners={runners}
      role={role}
      createOpen={createOpen}
      onOpenCreate={() => setCreateOpen(true)}
      onCloseCreate={() => setCreateOpen(false)}
    />
  </div>;
}
