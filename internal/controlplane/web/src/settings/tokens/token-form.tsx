import { useState, type ChangeEvent, type FormEvent, type KeyboardEvent } from "react";
import { KeyRound, LoaderCircle } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { PanelSection } from "@/components/ui/panel";
import { Select } from "@/components/ui/select";
import type { NewToken } from "./use-tokens";
import { tokenKind, tokenKinds, validateTokenName } from "../../settings";

// TokenForm names a new token and says what it is for: a person, a bot with a
// scope, or a runner. The hint under the kind says what that token can do.
// Cancel, or Escape anywhere in the form, puts it away.
export function TokenForm({ busy, creating, onCreate, onCancel }: { busy: unknown; creating: boolean; onCreate: (token: NewToken) => Promise<void>; onCancel: () => void }) {
  const [name, setName] = useState("");
  const [kind, setKind] = useState(tokenKinds[0].value);
  const check = validateTokenName(name);
  const chosen = tokenKind(kind);
  const locked = Boolean(busy);
  const ready = Boolean(check.name) && !check.error && !locked;

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (!ready) return;
    await onCreate({ name: check.name, role: chosen.role, scope: chosen.scope });
  }

  function keyDown(event: KeyboardEvent) {
    if (event.key !== "Escape" || locked) return;
    event.stopPropagation();
    onCancel();
  }

  return <PanelSection>
    <form data-token-form aria-label="New token" onSubmit={submit} onKeyDown={keyDown} className="flex min-w-0 flex-col gap-4">
      <div className="flex min-w-0 flex-col gap-3 sm:flex-row sm:items-start">
        <Field label="Name" hint={check.error ? undefined : "Who or what holds it, such as alice or mac-mini"} error={check.error} className="sm:flex-1">
          <Input id="token-name" value={name} onChange={(event: ChangeEvent<HTMLInputElement>) => setName(event.target.value)} placeholder="mac-mini" autoComplete="off" spellCheck={false} autoFocus disabled={locked} className="font-mono" />
        </Field>
        <Field label="Kind" hint={chosen.hint} className="sm:w-72">
          <Select id="token-role" value={kind} onChange={(event: ChangeEvent<HTMLSelectElement>) => setKind(event.target.value)} disabled={locked}>
            {tokenKinds.map(option => <option key={option.value} value={option.value}>{option.label}</option>)}
          </Select>
        </Field>
      </div>
      <div className="flex flex-wrap items-center gap-2">
        <Button type="submit" variant="primary" disabled={!ready} aria-busy={creating || undefined}>
          {creating ? <LoaderCircle className="motion-safe:animate-spin-running" aria-hidden="true" /> : <KeyRound aria-hidden="true" />}
          {creating ? "Creating" : "Create token"}
        </Button>
        <Button variant="ghost" onClick={onCancel} disabled={locked}>Cancel</Button>
      </div>
    </form>
  </PanelSection>;
}
