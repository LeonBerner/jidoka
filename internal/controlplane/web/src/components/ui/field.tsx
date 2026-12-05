import { Children, cloneElement, useId, type ReactElement, type ReactNode } from "react";
import { cn } from "@/lib/utils";

// Field puts a label over one control, with a hint under it, or the error in
// its place. It gives the control its id and adds the words under it to the
// control's aria-describedby, so the control announces them. An action sits
// at the far end of the label's line, such as a reset for what was edited;
// given as null it still holds the line's height, so showing it moves nothing.
export function Field({ label, hint, error, optional = false, action, className, children }: {
  label: ReactNode;
  hint?: ReactNode;
  error?: ReactNode;
  optional?: boolean;
  action?: ReactNode;
  className?: string;
  children: ReactElement<{ id?: string; "aria-describedby"?: string; "aria-invalid"?: boolean }>;
}) {
  const id = useId();
  const control = Children.only(children);
  const controlID = control.props.id || id;
  const noteID = `${controlID}-note`;
  const note = error || hint;
  const describedBy = [control.props["aria-describedby"], note && noteID].filter(Boolean).join(" ");
  return <div data-slot="field" className={cn("flex min-w-0 flex-col gap-1", className)}>
    <div className={cn("flex items-center justify-between gap-2", action !== undefined && "min-h-(--size-element-sm)")}>
      <label htmlFor={controlID} className="text-xs font-medium text-text-secondary">
        {label}
        {optional && <span className="font-normal text-text-tertiary"> (optional)</span>}
      </label>
      {action}
    </div>
    {cloneElement(control, {
      id: controlID,
      "aria-describedby": describedBy || undefined,
      "aria-invalid": error ? true : undefined,
    })}
    {note && <p id={noteID} className={cn("text-xs", error ? "text-(--status-stopped-fg)" : "text-text-tertiary")} role={error ? "alert" : undefined}>{note}</p>}
  </div>;
}
