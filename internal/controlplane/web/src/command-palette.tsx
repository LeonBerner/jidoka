import { useEffect, useMemo, useRef, useState, type KeyboardEvent } from "react";
import * as DialogPrimitive from "@radix-ui/react-dialog";
import { Check, CornerDownLeft, LoaderCircle, Search } from "lucide-react";
import type { UserRole } from "@/gen/jidoka/v1/identity_pb";
import type { Job } from "@/gen/jidoka/v1/jobs_pb";
import { cn } from "@/lib/utils";
import { Kbd } from "./app-shell";
import { describeError, jobs as jobsClient, SignedOutError } from "./client";
import { decideGate, type InboxItem } from "./inbox";
import { recentJobsRequest } from "./jobs";
import { filterCommands, paletteCommands, type PaletteCommand } from "./palette";

// CommandPalette is ⌘K: one field that jumps to any page, finds a job by its
// title, ID or repository, starts a new job, or approves a gate. It is an ARIA
// combobox over a listbox. The arrow keys move through the results, Enter
// runs one, Escape closes, and a polite live region says how many results
// there are and what a command did.
type CommandPaletteProps = {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  role?: UserRole;
  inbox: InboxItem[];
  onDecided?: () => unknown;
  onSignedOut?: () => void;
};

export function CommandPalette({ open, onOpenChange, role, inbox, onDecided, onSignedOut }: CommandPaletteProps) {
  // The palette opens from a shortcut as often as from a button, so on close
  // focus goes back to whatever had it, not to a trigger.
  const opener = useRef<Element | null>(null);
  useEffect(() => {
    if (open) opener.current = document.activeElement;
  }, [open]);
  const restoreFocus = (event: Event) => {
    event.preventDefault();
    if (opener.current?.isConnected) (opener.current as HTMLElement).focus();
  };
  return <DialogPrimitive.Root open={open} onOpenChange={onOpenChange}>
    <DialogPrimitive.Portal>
      <DialogPrimitive.Overlay className="fixed inset-0 z-50 bg-(--color-scrim)" />
      <DialogPrimitive.Content
        data-slot="command-palette"
        aria-describedby={undefined}
        onCloseAutoFocus={restoreFocus}
        className="fixed top-[12dvh] left-1/2 z-50 flex max-h-[76dvh] w-[calc(100vw-var(--spacing-4))] max-w-(--size-dialog) -translate-x-1/2 flex-col overflow-hidden rounded-container border border-border-subtle bg-background-overlay shadow-(--shadow-med) focus:outline-none"
      >
        <DialogPrimitive.Title className="sr-only">Command palette</DialogPrimitive.Title>
        {open && <Palette role={role} inbox={inbox} onClose={() => onOpenChange(false)} onDecided={onDecided} onSignedOut={onSignedOut} />}
      </DialogPrimitive.Content>
    </DialogPrimitive.Portal>
  </DialogPrimitive.Root>;
}

function announce(count: number, query: string) {
  if (!query.trim()) return "";
  if (!count) return `No results for ${query.trim()}`;
  return count === 1 ? "1 result" : `${count} results`;
}

function Palette({ role, inbox, onClose, onDecided, onSignedOut }: Omit<CommandPaletteProps, "open" | "onOpenChange"> & { onClose: () => void }) {
  const [query, setQuery] = useState("");
  const [jobs, setJobs] = useState<Job[]>([]);
  const [jobsFailed, setJobsFailed] = useState(false);
  const [active, setActive] = useState(0);
  const [busy, setBusy] = useState("");
  const [status, setStatus] = useState("");
  const [error, setError] = useState("");

  useEffect(() => {
    const controller = new AbortController();
    jobsClient.listJobs(recentJobsRequest(100), { signal: controller.signal })
      .then(found => setJobs(found.jobs))
      .catch(failure => {
        if (controller.signal.aborted) return;
        if (failure instanceof SignedOutError) onSignedOut?.();
        else setJobsFailed(true);
      });
    return () => controller.abort();
  }, [onSignedOut]);

  const results = useMemo(() => filterCommands(paletteCommands({ role, inbox, jobs }), query), [role, inbox, jobs, query]);
  const current = Math.min(active, Math.max(0, results.length - 1));
  const activeID = results[current] ? optionID(results[current]) : undefined;

  useEffect(() => {
    if (activeID) document.getElementById(activeID)?.scrollIntoView?.({ block: "nearest" });
  }, [activeID]);

  async function run(command: PaletteCommand | undefined) {
    if (!command || busy) return;
    if (command.href) {
      onClose();
      window.location.hash = command.href;
      return;
    }
    if (!command.approve) return;
    setBusy(command.id);
    setError("");
    setStatus("");
    try {
      await decideGate(command.approve, "approve");
      setStatus(`Approved. ${command.label.replace(/^Approve /, "")} runs on.`);
      await onDecided?.();
    } catch (failure) {
      if (failure instanceof SignedOutError) onSignedOut?.();
      else setError(`Couldn’t approve the gate. ${describeError(failure)}`);
    } finally {
      setBusy("");
    }
  }

  function onKeyDown(event: KeyboardEvent) {
    if (!results.length) return;
    if (event.key === "ArrowDown" || event.key === "ArrowUp") {
      event.preventDefault();
      const step = event.key === "ArrowDown" ? 1 : -1;
      setActive((current + step + results.length) % results.length);
    } else if (event.key === "Enter") {
      event.preventDefault();
      run(results[current]);
    }
  }

  const groups = [...new Set(results.map(command => command.group))];
  return <>
    <div className="flex h-(--size-row-touch) shrink-0 items-center gap-2 border-b border-border-subtle px-4">
      <Search className="size-(--size-icon-md) shrink-0 text-text-secondary" aria-hidden="true" />
      <input
        autoFocus
        role="combobox"
        aria-label="Search pages, jobs and commands"
        aria-expanded={results.length > 0}
        aria-controls="palette-results"
        aria-autocomplete="list"
        aria-activedescendant={activeID}
        placeholder="Search pages, jobs and commands"
        className="h-full min-w-0 flex-1 bg-transparent text-base text-text-primary outline-none placeholder:text-text-tertiary"
        value={query}
        onChange={event => { setQuery(event.target.value); setActive(0); setStatus(""); setError(""); }}
        onKeyDown={onKeyDown}
        spellCheck={false}
        autoComplete="off"
      />
    </div>
    <div id="palette-results" role="listbox" aria-label="Results" className="min-h-0 flex-1 overflow-y-auto p-2">
      {groups.map(group => <div key={group} role="group" aria-labelledby={`palette-group-${slug(group)}`} className="flex flex-col pb-2 last:pb-0">
        <div id={`palette-group-${slug(group)}`} role="presentation" className="px-2 pt-1 pb-1 text-xs font-medium text-text-secondary">{group}</div>
        {results.map((command, index) => command.group !== group ? null : <div
          key={command.id}
          id={optionID(command)}
          role="option"
          aria-selected={index === current}
          aria-disabled={busy === command.id || undefined}
          onMouseMove={() => index !== current && setActive(index)}
          onClick={() => run(command)}
          className={cn(
            "flex min-h-(--size-element-md) cursor-pointer items-center gap-3 rounded-element px-2 py-1 text-base text-text-primary",
            "aria-selected:bg-background-hover",
          )}
        >
          <span className="flex min-w-0 flex-1 flex-col">
            <span className="truncate">{busy === command.id ? "Approving" : command.label}</span>
            {command.detail && <span className="truncate text-xs text-text-secondary">{command.detail}</span>}
          </span>
          {busy === command.id && <LoaderCircle className="size-(--size-icon-md) shrink-0 text-text-secondary motion-safe:animate-spin-running" aria-hidden="true" />}
          {command.approve && busy !== command.id && <Check className="size-(--size-icon-md) shrink-0 text-text-secondary" aria-hidden="true" />}
          {command.keys && command.keys.length > 0 && <span className="flex shrink-0 gap-1">
            <span className="sr-only">, shortcut {command.keys.join(" ")}</span>
            {command.keys.map(key => <span key={key} aria-hidden="true"><Kbd>{key}</Kbd></span>)}
          </span>}
        </div>)}
      </div>)}
      {!results.length && <p className="px-2 py-6 text-center text-sm text-text-secondary">No pages, jobs or commands match “{query.trim()}”</p>}
    </div>
    <div className="flex shrink-0 flex-wrap items-center gap-x-4 gap-y-1 border-t border-border-subtle px-4 py-2 text-xs text-text-secondary">
      {error ? <p role="alert" className="text-(--status-stopped-fg)">{error}</p> : status ? <p className="text-text-primary">{status}</p> : <>
        <span className="flex items-center gap-1"><Kbd>↑</Kbd><Kbd>↓</Kbd>to move</span>
        <span className="flex items-center gap-1"><Kbd><CornerDownLeft className="size-3" aria-label="Enter" /></Kbd>to run</span>
        <span className="flex items-center gap-1"><Kbd>Esc</Kbd>to close</span>
        {jobsFailed && <span>Jobs couldn’t load, so search finds pages and commands only</span>}
      </>}
    </div>
    <div role="status" aria-live="polite" aria-atomic="true" className="sr-only">{status || announce(results.length, query)}</div>
  </>;
}

function slug(text: string) {
  return text.toLowerCase().replace(/[^a-z0-9]+/g, "-");
}

function optionID(command: PaletteCommand) {
  return `palette-option-${slug(command.id)}`;
}
