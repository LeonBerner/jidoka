import { useState } from "react";
import { describeError, SignedOutError, tokens as tokensClient } from "../../client";
import type { Token, TokenRole, TokenScope } from "../../gen/jidoka/v1/tokens_pb";
import { sentence } from "../../settings";
import { useResource, type Resource } from "../use-resource";

const tokenList: Resource<Token[]> = {
  key: "ListTokens",
  load: async () => (await tokensClient.listTokens({})).tokens,
};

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
// other control waits. secret is the full token the last create or regenerate
// returned: the server keeps only its hash, so it is never shown again once
// dismissed, and it lives here, not in the page cache.
export function useTokens(onSignedOut?: () => void) {
  const { data: tokens, error: loadError, refreshing, retrying, retry, setData } = useResource(tokenList, onSignedOut);
  const [busy, setBusy] = useState<Busy | null>(null);
  const [actionError, setActionError] = useState("");
  const [secret, setSecret] = useState<Secret | null>(null);

  async function run<T extends { tokens: Token[] }>(name: string, kind: string, request: () => Promise<T>): Promise<T | null> {
    if (busy) return null;
    setBusy({ name, kind });
    setActionError("");
    try {
      const next = await request();
      setData(next.tokens);
      return next;
    } catch (failure) {
      if (failure instanceof SignedOutError) onSignedOut?.();
      else setActionError(sentence(describeError(failure)));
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
    loadError,
    refreshing: Boolean(tokens && refreshing),
    retrying,
    retry,
    busy,
    actionError,
    secret,
    dismissSecret: () => setSecret(null),
    clearError: () => setActionError(""),
    create: async (body: NewToken) => reveal(await run("", "create", () => tokensClient.createToken(body)), "created"),
    regenerate: async (name: string) => reveal(await run(name, "regenerate", () => tokensClient.regenerateToken({ name })), "regenerated"),
    revoke: async (name: string) => {
      // Revoking the token this browser signed in with ends its session.
      const own = Boolean(tokens?.find(token => token.name === name && token.current));
      const done = Boolean(await run(name, "revoke", () => tokensClient.revokeToken({ name })));
      if (done && own) onSignedOut?.();
      if (done) setSecret(current => (current?.name === name ? null : current));
      return done;
    },
  };
}

// Tokens is what the tokens page and its tables hold: the tokens, and the
// changes to make to them.
export type Tokens = ReturnType<typeof useTokens>;
