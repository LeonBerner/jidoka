import type { FocusEvent } from "react";
import { CopyButton } from "@/components/ui/copy-button";
import { Input } from "@/components/ui/input";
import { PanelSection } from "@/components/ui/panel";
import { inviteTarget } from "../people";
import type { InviteLink as InviteLinkValue } from "./use-team";

// InviteLink shows the one-time link an invite made. Jidoka keeps only its
// hash, so this is the one chance to copy it. The link sits in a read-only
// field, so it can be selected and copied by hand when the clipboard refuses.
export function InviteLink({ link }: { link: InviteLinkValue }) {
  const who = link.invite ? inviteTarget(link.invite).name : "";
  return <PanelSection data-invite-link role="status" className="gap-2">
    <h3 className="text-base font-medium text-text-primary">Invite link{who && ` for ${who}`}</h3>
    <p className="max-w-(--size-prose) text-sm text-pretty text-text-secondary">Send it to them yourself. Jidoka shows it only this once.</p>
    <div className="flex min-w-0 items-center gap-2">
      <Input readOnly value={link.url} aria-label="Invite link" onFocus={(event: FocusEvent<HTMLInputElement>) => event.target.select()} className="font-mono text-sm" />
      <CopyButton value={link.url} label="Copy invite link" size="md" />
    </div>
  </PanelSection>;
}
