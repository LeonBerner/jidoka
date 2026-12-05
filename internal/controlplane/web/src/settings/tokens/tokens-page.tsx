import { useEffect, useRef, useState, type ReactNode } from "react";
import { Plus } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Disclosure } from "@/components/ui/disclosure";
import { EmptyState } from "@/components/ui/empty-state";
import { ErrorBanner } from "@/components/ui/error-banner";
import { Panel } from "@/components/ui/panel";
import type { Token } from "../../gen/jidoka/v1/tokens_pb";
import { tokenLine } from "../../settings";
import { SettingsHead } from "../head";
import { TableSkeleton } from "../table-skeleton";
import { useConfirm } from "../use-confirm";
import { TokenForm } from "./token-form";
import { TokenSecret } from "./token-secret";
import { RevokedTable, TokensTable } from "./tokens-table";
import { useTokens, type NewToken } from "./use-tokens";

const skeletonColumns = [["", "h-5 w-40"], ["max-sm:hidden", "w-20"], ["max-lg:hidden", "w-24"], ["max-md:hidden", "w-16"], ["flex-none justify-end", "h-(--size-element-sm) w-16 sm:w-44"]];

function Active({ tokens, children }: { tokens: Token[] | null; children: ReactNode }) {
  if (!tokens) return <Panel title="Active tokens"><TableSkeleton label="Loading tokens" columns={skeletonColumns} rows={3} /></Panel>;
  if (!tokens.length) {
    return <EmptyState title="No active tokens">
      <p>People, bots and runners each sign in with a token of their own. Make one with New token, then hand it to whoever holds it.</p>
    </EmptyState>;
  }
  return <Panel title="Active tokens">{children}</Panel>;
}

// TokensPage makes, regenerates and revokes the tokens people, bots and
// runners sign in with. A new token's full value shows once, at the top of the
// page; regenerating or revoking one asks first, in place, and says what
// stops working.
export function TokensPage({ onSignedOut }: { onSignedOut?: () => void }) {
  const tokens = useTokens(onSignedOut);
  const confirm = useConfirm();
  const [creating, setCreating] = useState(false);
  const newToken = useRef<HTMLButtonElement>(null);
  const refocus = useRef(false);
  const loaded = Boolean(tokens.tokens);
  const loading = !loaded && !tokens.loadError;

  // Closing the form or putting the secret away gives the focus back to New
  // token, since the control the keyboard was on is gone.
  useEffect(() => {
    if (!refocus.current || creating) return;
    refocus.current = false;
    newToken.current?.focus();
  });

  function open() {
    confirm.close();
    tokens.clearError();
    setCreating(true);
  }

  function cancel() {
    refocus.current = true;
    tokens.clearError();
    setCreating(false);
  }

  async function create(body: NewToken) {
    if (await tokens.create(body)) setCreating(false);
  }

  function done() {
    refocus.current = true;
    tokens.dismissSecret();
  }

  return <>
    <SettingsHead
      title="Tokens"
      sub={loaded && tokenLine(tokens.tokens ?? [])}
      loading={loading}
      refreshing={tokens.refreshing}
      actions={loaded && !creating && <Button ref={newToken} variant="primary" onClick={open} disabled={Boolean(tokens.busy)}><Plus aria-hidden="true" />New token</Button>}
    />
    <p className="max-w-(--size-prose) text-sm text-pretty text-text-secondary">People, bots and runners sign in with tokens. Jidoka keeps only a token’s hash and its first few characters, so the full token shows once, when it is made.</p>
    {tokens.secret && <TokenSecret secret={tokens.secret} onDone={done} />}
    {tokens.actionError && <ErrorBanner message={tokens.actionError} />}
    {creating && <Panel title="New token">
      <TokenForm busy={tokens.busy} creating={tokens.busy?.kind === "create"} onCreate={create} onCancel={cancel} />
    </Panel>}
    {tokens.loadError && <ErrorBanner message={tokens.loadError} onRetry={tokens.retry} retrying={tokens.retrying} />}
    {(loaded || loading) && <Active tokens={tokens.active}>
      <TokensTable tokens={tokens.active || []} busy={tokens.busy} confirm={confirm} onRegenerate={tokens.regenerate} onRevoke={tokens.revoke} />
    </Active>}
    {tokens.revoked.length > 0 && <Disclosure title="Revoked tokens" summary={`${tokens.revoked.length} ${tokens.revoked.length === 1 ? "token" : "tokens"}`}>
      <Panel><RevokedTable tokens={tokens.revoked} /></Panel>
    </Disclosure>}
  </>;
}
