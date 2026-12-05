import React, { useState } from "react";
import { LoaderCircle, UserPlus } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { roles } from "../people.js";

const targets = {
  github: { label: "GitHub username", placeholder: "octocat", type: "text" },
  email: { label: "Email address", placeholder: "alice@company.com", type: "email" },
};

// InviteForm makes a one-time invite for a GitHub login or an email address,
// with the role the person gets when they accept it.
export function InviteForm({ busy, creating, onCreate }) {
  const [kind, setKind] = useState("github");
  const [value, setValue] = useState("");
  const [role, setRole] = useState("member");
  const target = targets[kind];
  const locked = Boolean(busy);

  async function submit(event) {
    event.preventDefault();
    const trimmed = value.trim();
    if (!trimmed || locked) return;
    const body = kind === "github" ? { role, github_login: trimmed } : { role, email: trimmed };
    if (await onCreate(body)) setValue("");
  }

  return <form data-invite-form onSubmit={submit} className="flex min-w-0 flex-col gap-3 sm:flex-row sm:items-start">
    <Field label="Invite by" className="sm:w-40">
      <Select id="invite-target-type" value={kind} onChange={event => setKind(event.target.value)} disabled={locked}>
        <option value="github">GitHub username</option>
        <option value="email">Email</option>
      </Select>
    </Field>
    <Field label={target.label} className="sm:flex-1">
      <Input id="invite-target-value" type={target.type} placeholder={target.placeholder} value={value} onChange={event => setValue(event.target.value)} autoComplete="off" spellCheck={false} disabled={locked} />
    </Field>
    <Field label="Role" className="sm:w-32">
      <Select id="invite-role" value={role} onChange={event => setRole(event.target.value)} disabled={locked}>
        {roles.map(([name, label]) => <option key={name} value={name}>{label}</option>)}
      </Select>
    </Field>
    {/* The button lines up with the controls, under the fields' labels. */}
    <Button type="submit" variant="primary" className="sm:mt-5" disabled={locked || !value.trim()} aria-busy={creating || undefined}>
      {creating ? <LoaderCircle className="motion-safe:animate-spin-running" aria-hidden="true" /> : <UserPlus aria-hidden="true" />}
      {creating ? "Creating" : "Create invite"}
    </Button>
  </form>;
}
