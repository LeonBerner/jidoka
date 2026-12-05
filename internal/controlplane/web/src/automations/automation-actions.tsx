import { useEffect, useRef, useState } from "react";
import { Pencil, Play, Trash2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { ConfirmInline } from "@/components/ui/confirm-inline";
import { IconButton } from "@/components/ui/icon-button";
import type { Automation } from "@/gen/jidoka/v1/automations_pb";

// On a phone, where the actions sit on a row of their own, each is as big as a
// finger.
const touchButton = "max-md:h-(--size-hit-target)";
const touchIcon = "max-md:size-(--size-hit-target)";

// useDelete asks before an automation is deleted, in place of its buttons.
// Keep, or Escape, puts focus back on Delete; a delete that fails does too,
// and the page says why.
// AutomationActionHandlers are what the actions do to the automation they are on.
export type AutomationActionHandlers = {
  onRun: (automation: Automation) => void;
  onEdit: (automation: Automation) => void;
  onDelete: (automation: Automation) => Promise<void> | void;
};

function useDelete(automation: Automation, onDelete: AutomationActionHandlers["onDelete"]) {
  const [confirming, setConfirming] = useState(false);
  const [busy, setBusy] = useState(false);
  const trigger = useRef<HTMLButtonElement>(null);
  const reopened = useRef(false);

  useEffect(() => {
    if (!confirming && reopened.current) trigger.current?.focus();
  }, [confirming]);

  function keep() {
    reopened.current = true;
    setConfirming(false);
  }

  async function confirm() {
    setBusy(true);
    try {
      await onDelete(automation);
    } finally {
      setBusy(false);
      keep();
    }
  }

  return { confirming, busy, trigger, ask: () => setConfirming(true), keep, confirm };
}

// AutomationActions is what a person may do with one automation: run it, and
// for one saved in Jidoka edit or delete it. An automation from a file has no
// Edit or Delete, because its file is where it changes.
export function AutomationActions({ automation, onRun, onEdit, onDelete }: AutomationActionHandlers & { automation: Automation }) {
  const removal = useDelete(automation, onDelete);
  if (removal.confirming) {
    return <ConfirmInline
      label={`Delete ${automation.name}?`}
      message="This cannot be undone"
      confirmLabel="Delete"
      busyLabel="Deleting"
      busy={removal.busy}
      onConfirm={removal.confirm}
      onCancel={removal.keep}
    />;
  }
  // Run comes last, so it sits at the same edge on every row, with or without
  // Edit and Delete beside it.
  return <span className="inline-flex items-center justify-end gap-1">
    {automation.editable && <>
      <IconButton size="sm" className={touchIcon} label={`Edit ${automation.name}`} onClick={() => onEdit(automation)}><Pencil aria-hidden="true" /></IconButton>
      <IconButton size="sm" className={touchIcon} ref={removal.trigger} label={`Delete ${automation.name}`} onClick={removal.ask}><Trash2 aria-hidden="true" /></IconButton>
    </>}
    <Button size="sm" className={touchButton} onClick={() => onRun(automation)} aria-label={`Run ${automation.name}`}>
      <Play aria-hidden="true" />Run
    </Button>
  </span>;
}
