import { Pencil, Play, Trash2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { ConfirmInline } from "@/components/ui/confirm-inline";
import { IconButton } from "@/components/ui/icon-button";
import type { Automation } from "@/gen/jidoka/v1/automations_pb";
import { useConfirmButton } from "@/components/use-confirm-button";

const touchButton = "max-md:h-(--size-hit-target)";
const touchIcon = "max-md:size-(--size-hit-target)";

export type AutomationActionHandlers = {
  onRun: (automation: Automation) => void;
  onEdit: (automation: Automation) => void;
  onDelete: (automation: Automation) => Promise<void> | void;
};

export function AutomationActions({ automation, onRun, onEdit, onDelete }: AutomationActionHandlers & { automation: Automation }) {
  const removal = useConfirmButton(async () => onDelete(automation));
  if (removal.confirming) {
    return <ConfirmInline
      {...removal.question}
      label={`Delete ${automation.name}?`}
      message="This cannot be undone"
      confirmLabel="Delete"
      busyLabel="Deleting"
    />;
  }
  // Run comes last, so it sits at the same edge on every row, with or without
  // Edit and Delete beside it.
  return <span className="inline-flex items-center justify-end gap-1">
    {automation.editable && <>
      <IconButton size="sm" className={touchIcon} label={`Edit ${automation.name}`} onClick={() => onEdit(automation)}><Pencil aria-hidden="true" /></IconButton>
      <IconButton size="sm" className={touchIcon} {...removal.button} label={`Delete ${automation.name}`}><Trash2 aria-hidden="true" /></IconButton>
    </>}
    <Button size="sm" className={touchButton} onClick={() => onRun(automation)} aria-label={`Run ${automation.name}`}>
      <Play aria-hidden="true" />Run
    </Button>
  </span>;
}
