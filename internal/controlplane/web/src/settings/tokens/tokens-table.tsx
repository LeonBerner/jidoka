import { RefreshCw, Trash2 } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Code } from "@/components/ui/code";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow, TableRowHead } from "@/components/ui/table";
import { relativeTime } from "../../display";
import { dayLabel, regenerateConsequence, revokeConsequence, roleLabel, scopeLabel, tokenPrefixLabel } from "../../settings";
import type { ReactNode } from "react";
import type { Timestamp } from "@bufbuild/protobuf/wkt";
import { timestampISO } from "@/lib/timestamp";
import type { Token } from "../../gen/jidoka/v1/tokens_pb";
import { ConfirmRow } from "../confirm-row";
import { Stamp } from "../stamp";
import type { Confirm } from "../use-confirm";
import type { Tokens } from "./use-tokens";

const activeColumns = 5;

function Day({ value }: { value: Timestamp | undefined }) {
  return <Stamp at={value}>{dayLabel(value)}</Stamp>;
}

function LastUsed({ value }: { value: Timestamp | undefined }) {
  if (!value) return <span className="text-text-tertiary">Never</span>;
  return <Stamp at={value}>{relativeTime(value)}</Stamp>;
}

function Prefix({ value }: { value: string }) {
  if (!value) return <span className="text-text-tertiary">{tokenPrefixLabel(value)}</span>;
  return <Code>{tokenPrefixLabel(value)}</Code>;
}

// TokenName names a token's row: its name, then what it is. On a phone, where
// the other columns hide, the line under the name says when it was last used.
function TokenName({ token, revoked = false }: { token: Token; revoked?: boolean }) {
  const [role, about] = roleLabel(token.role, token.scope);
  const scope = scopeLabel(token.scope);
  return <TableRowHead className="py-2 font-normal">
    <div className="flex min-w-0 flex-col gap-1">
      <span className="flex min-w-0 flex-wrap items-center gap-2">
        <span className="font-mono font-medium break-all text-text-primary">{token.name}</span>
        {token.current && <Badge>You</Badge>}
        <Badge title={about}>{role}</Badge>
        {scope && <Badge title={scope[1]}>{scope[0]}</Badge>}
      </span>
      <span className="text-xs text-text-secondary md:hidden">
        {revoked ? <>Revoked <Day value={token.revokedAt} /></> : token.lastUsedAt ? <>Last used <LastUsed value={token.lastUsedAt} /></> : "Never used"}
      </span>
    </div>
  </TableRowHead>;
}

function TokenRow({ token, busy, confirm, onRegenerate, onRevoke }: { token: Token; busy: Tokens["busy"]; confirm: Confirm; onRegenerate: () => Promise<boolean>; onRevoke: () => Promise<boolean> }) {
  const { asking } = confirm;
  const locked = Boolean(busy || asking);
  const mine = busy?.name === token.name ? busy.kind : "";
  const regenerateKey = `regenerate:${token.name}`;
  const revokeKey = `revoke:${token.name}`;

  async function answer(request: () => Promise<boolean>) {
    if (await request()) confirm.close();
  }

  return <>
    <TableRow data-token={token.name}>
      <TokenName token={token} />
      <TableCell className="whitespace-nowrap max-sm:hidden"><Prefix value={token.prefix} /></TableCell>
      <TableCell className="whitespace-nowrap text-text-secondary max-lg:hidden"><Day value={token.createdAt} /></TableCell>
      <TableCell className="whitespace-nowrap text-text-secondary max-md:hidden"><LastUsed value={token.lastUsedAt} /></TableCell>
      <TableCell className="py-2 text-right">
        <span className="inline-flex items-center justify-end gap-1">
          <Button ref={confirm.trigger(regenerateKey)} variant="ghost" size="sm" disabled={locked} aria-label={`Regenerate ${token.name}`} onClick={() => confirm.ask(regenerateKey)}>
            <RefreshCw aria-hidden="true" /><span className="max-sm:sr-only">Regenerate</span>
          </Button>
          <Button ref={confirm.trigger(revokeKey)} variant="ghost" size="sm" disabled={locked} aria-label={`Revoke ${token.name}`} onClick={() => confirm.ask(revokeKey)}>
            <Trash2 aria-hidden="true" /><span className="max-sm:sr-only">Revoke</span>
          </Button>
        </span>
      </TableCell>
    </TableRow>
    {asking?.key === regenerateKey && <ConfirmRow
      columns={activeColumns}
      label={`Regenerate ${token.name}?`}
      message={regenerateConsequence(token)}
      confirmLabel="Regenerate token"
      busyLabel="Regenerating"
      busy={mine === "regenerate"}
      onConfirm={() => answer(onRegenerate)}
      onCancel={confirm.keep}
    />}
    {asking?.key === revokeKey && <ConfirmRow
      columns={activeColumns}
      label={`Revoke ${token.name}?`}
      message={revokeConsequence(token)}
      confirmLabel="Revoke token"
      busyLabel="Revoking"
      busy={mine === "revoke"}
      onConfirm={() => answer(onRevoke)}
      onCancel={confirm.keep}
    />}
  </>;
}

function Head({ children }: { children: ReactNode }) {
  return <TableHeader className="static">
    <TableRow>
      <TableHead>Token</TableHead>
      <TableHead className="max-sm:hidden">Prefix</TableHead>
      <TableHead className="max-lg:hidden">Created</TableHead>
      {children}
    </TableRow>
  </TableHeader>;
}

// TokensTable lists the tokens that still work: who or what each one is, its
// prefix to match against a config file, and when it was made and last used.
// Regenerating or revoking one asks first, in a row under it.
export function TokensTable({ tokens, busy, confirm, onRegenerate, onRevoke }: { tokens: Token[]; busy: Tokens["busy"]; confirm: Confirm; onRegenerate: (name: string) => Promise<boolean>; onRevoke: (name: string) => Promise<boolean> }) {
  return <Table label="Tokens" flush>
    <Head>
      <TableHead className="max-md:hidden">Last used</TableHead>
      <TableHead className="text-right"><span className="sr-only">Actions</span></TableHead>
    </Head>
    <TableBody>
      {tokens.map(token => <TokenRow
        key={`${token.name}-${timestampISO(token.createdAt)}`}
        token={token}
        busy={busy}
        confirm={confirm}
        onRegenerate={() => onRegenerate(token.name)}
        onRevoke={() => onRevoke(token.name)}
      />)}
    </TableBody>
  </Table>;
}

// RevokedTable lists the tokens that no longer work, and when each stopped.
export function RevokedTable({ tokens }: { tokens: Token[] }) {
  return <Table label="Revoked tokens" flush>
    <Head>
      <TableHead className="max-md:hidden">Revoked</TableHead>
    </Head>
    <TableBody>
      {tokens.map((token, index) => <TableRow key={`${token.name}-${timestampISO(token.createdAt)}-${index}`} data-token={token.name} data-revoked>
        <TokenName token={token} revoked />
        <TableCell className="whitespace-nowrap max-sm:hidden"><Prefix value={token.prefix} /></TableCell>
        <TableCell className="whitespace-nowrap text-text-secondary max-lg:hidden"><Day value={token.createdAt} /></TableCell>
        <TableCell className="whitespace-nowrap text-text-secondary max-md:hidden"><Day value={token.revokedAt} /></TableCell>
      </TableRow>)}
    </TableBody>
  </Table>;
}
