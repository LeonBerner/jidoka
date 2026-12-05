import { useEffect, useRef, type FocusEvent } from "react";
import { Check } from "lucide-react";
import { Banner } from "@/components/ui/banner";
import { Button } from "@/components/ui/button";
import { CopyButton } from "@/components/ui/copy-button";
import { Input } from "@/components/ui/input";
import type { Secret } from "./use-tokens";

// TokenSecret shows the full token a create or regenerate just made. Jidoka
// keeps only its hash, so this is the one chance to copy it: it leads the page
// on the attention tint, since a person has to act now, and takes the focus so
// the keyboard lands on it. The token sits in a read-only field, so it can be
// selected and copied by hand when the clipboard refuses. Only Done puts it
// away, so a stray Escape cannot lose it.
export function TokenSecret({ secret, onDone }: { secret: Secret; onDone: () => void }) {
  const field = useRef<HTMLInputElement>(null);
  useEffect(() => {
    field.current?.focus();
  }, [secret.token]);

  // Selecting the token scrolls the field to its end; scroll back, so the
  // prefix that matches the table shows.
  function selectAll(event: FocusEvent<HTMLInputElement>) {
    event.target.select();
    event.target.scrollLeft = 0;
  }

  const title = secret.action === "regenerated" ? `Copy the new token for ${secret.name} now` : `Copy the token for ${secret.name} now`;
  return <section data-token-secret aria-label="New token value">
    <Banner state="attention" title={title}>
      <p>It won’t be shown again. Jidoka keeps only its hash, so a lost token has to be regenerated.</p>
      <div className="flex min-w-0 items-center gap-2 pt-2">
        <Input ref={field} readOnly value={secret.token} aria-label={`Token for ${secret.name}`} onFocus={selectAll} className="font-mono text-sm" />
        <CopyButton value={secret.token} label="Copy token" size="md" />
        <Button onClick={onDone}><Check aria-hidden="true" />Done</Button>
      </div>
    </Banner>
  </section>;
}
