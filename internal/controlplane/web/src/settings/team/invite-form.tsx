import { useState, type ChangeEvent, type FormEvent } from "react";
import { LoaderCircle, UserPlus } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { UserRole } from "../../gen/jidoka/v1/identity_pb";
import { roles } from "../people";
import type { NewInvite } from "./use-team";

const targets: Record<string, { label: string; placeholder: string; type: string }> = {
  github: { label: "GitHub username", placeholder: "octocat", type: "text" },
  email: { label: "Email address", placeholder: "alice@company.com", type: "email" },
};

// InviteForm makes a one-time invite for a GitHub login or an email address,
// with the role the person gets when they accept it.
export function InviteForm({ busy, creating, onCreate }: { busy: unknown; creating: boolean; onCreate: (invite: NewInvite) => Promise<boolean> }) {
  const [kind, setKind] = useState("github");
  const [value, setValue] = useState("");
  const [role, setRole] = useState(UserRole.MEMBER);
  const target = targets[kind];
  const locked = Boolean(busy);

  async function submit(event: FormEvent) {
    event.preventDefault();
    const trimmed = value.trim();
    if (!trimmed || locked) return;
    const body = kind === "github" ? { role, githubLogin: trimmed } : { role, email: trimmed };
    if (await onCreate(body)) setValue("");
  }

  return <form data-invite-form onSubmit={submit} className="flex min-w-0 flex-col gap-3 sm:flex-row sm:items-start">
    <Field label="Invite by" className="sm:w-40">
      <Select id="invite-target-type" value={kind} onChange={(event: ChangeEvent<HTMLSelectElement>) => setKind(event.target.value)} disabled={locked}>
        <option value="github">GitHub username</option>
        <option value="email">Email</option>
      </Select>
    </Field>
    <Field label={target.label} className="sm:flex-1">
      <Input id="invite-target-value" type={target.type} placeholder={target.placeholder} value={value} onChange={(event: ChangeEvent<HTMLInputElement>) => setValue(event.target.value)} autoComplete="off" spellCheck={false} disabled={locked} />
    </Field>
    <Field label="Role" className="sm:w-32">
      <Select id="invite-role" value={role} onChange={(event: ChangeEvent<HTMLSelectElement>) => setRole(Number(event.target.value) as UserRole)} disabled={locked}>
        {roles.map(([name, label]) => <option key={name} value={String(name)}>{label}</option>)}
      </Select>
    </Field>
    {/* The button lines up with the controls, under the fields' labels. */}
    <Button type="submit" variant="primary" className="sm:mt-5" disabled={locked || !value.trim()} aria-busy={creating || undefined}>
      {creating ? <LoaderCircle className="motion-safe:animate-spin-running" aria-hidden="true" /> : <UserPlus aria-hidden="true" />}
      {creating ? "Creating" : "Create invite"}
    </Button>
  </form>;
}
