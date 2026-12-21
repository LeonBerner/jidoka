import { useEffect, useRef, type FocusEvent } from "react";
import { Check } from "lucide-react";
import { Banner } from "@/components/ui/banner";
import { Button } from "@/components/ui/button";
import { CopyButton } from "@/components/ui/copy-button";
import { Input } from "@/components/ui/input";
import type { Secret } from "./use-tokens";

// Only Done puts the token away, so a stray Escape cannot lose it.
export function TokenSecret({ secret, onDone }: { secret: Secret; onDone: () => void }) {
  const field = useRef<HTMLInputElement>(null);
  useEffect(() => {
    field.current?.focus();
  }, [secret.token]);

  // A selection of the token scrolls the field to its end. Scroll back, so the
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
