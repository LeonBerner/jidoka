import { useState } from "react";
import { create } from "@bufbuild/protobuf";
import { useQuery } from "@connectrpc/connect-query";
import { ListTokensResponseSchema, TokenService, type Token, type TokenRole, type TokenScope } from "../../gen/jidoka/v1/tokens_pb";
import { errorText, useEndSession, useRetry, useRevalidating, useSeed, useWrite } from "../../query";
import { sentence } from "../../settings";

// A Busy is the change in flight: which token it is on, and what it is.
type Busy = { name: string; kind: string };

// A NewToken is what a token is made with: its name, and the role and scope it
// has.
export type NewToken = { name: string; role: TokenRole; scope: TokenScope };

// A Secret is the full value of the token the last create or regenerate made.
export type Secret = { token: string; name: string; action: "created" | "regenerated" };

// What a create or a regenerate answers with: the secret, the token it is the
// secret of, and every token after the change.
type Made = { secret: string; token?: Token; tokens: Token[] };

// useTokens loads the tokens and runs one change to them at a time. busy names
// the change in flight, so only its own control shows the spinner while every
// other control waits. Each change answers with every token after it, which
// replaces the cached list. secret is the full token the last create or
// regenerate returned: the server keeps only its hash, so it is never shown
// again once dismissed, and it lives here, not in the cache.
export function useTokens() {
  const list = useQuery(TokenService.method.listTokens, {}, { select: reply => reply.tokens });
  const { retry, retrying } = useRetry(list.refetch);
  const refreshing = useRevalidating(list.isFetching);
  const seed = useSeed();
  const endSession = useEndSession();
  const createToken = useWrite(TokenService.method.createToken, { invalidates: [] });
  const regenerateToken = useWrite(TokenService.method.regenerateToken, { invalidates: [] });
  const revokeToken = useWrite(TokenService.method.revokeToken, { invalidates: [] });
  const tokens = list.data ?? null;
  const [busy, setBusy] = useState<Busy | null>(null);
  const [actionError, setActionError] = useState("");
  const [secret, setSecret] = useState<Secret | null>(null);

  async function run<T extends { tokens: Token[] }>(name: string, kind: string, request: () => Promise<T>): Promise<T | null> {
    if (busy) return null;
    setBusy({ name, kind });
    setActionError("");
    try {
      const next = await request();
      await seed(TokenService.method.listTokens, {}, create(ListTokensResponseSchema, { tokens: next.tokens }));
      return next;
    } catch (failure) {
      setActionError(sentence(errorText(failure)));
      return null;
    } finally {
      setBusy(null);
    }
  }

  function reveal(made: Made | null, action: Secret["action"]): boolean {
    if (made?.token) setSecret({ token: made.secret, name: made.token.name, action });
    return Boolean(made);
  }

  return {
    tokens,
    active: tokens ? tokens.filter(token => !token.revokedAt) : null,
    revoked: tokens ? tokens.filter(token => token.revokedAt) : [],
    loadError: sentence(errorText(list.error)),
    refreshing: Boolean(tokens && refreshing),
    retrying,
    retry,
    busy,
    actionError,
    secret,
    dismissSecret: () => setSecret(null),
    clearError: () => setActionError(""),
    create: async (body: NewToken) => reveal(await run("", "create", () => createToken.mutateAsync(body)), "created"),
    regenerate: async (name: string) => reveal(await run(name, "regenerate", () => regenerateToken.mutateAsync({ name })), "regenerated"),
    revoke: async (name: string) => {
      // Revoking the token this browser signed in with ends its session.
      const own = Boolean(tokens?.find(token => token.name === name && token.current));
      const done = Boolean(await run(name, "revoke", () => revokeToken.mutateAsync({ name })));
      if (done && own) endSession();
      if (done) setSecret(current => (current?.name === name ? null : current));
      return done;
    },
  };
}

// Tokens is what the tokens page and its tables hold: the tokens, and the
// changes to make to them.
export type Tokens = ReturnType<typeof useTokens>;
