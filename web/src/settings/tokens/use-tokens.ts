import { useState } from "react";
import { create } from "@bufbuild/protobuf";
import { useQuery } from "@connectrpc/connect-query";
import { ListTokensResponseSchema, TokenService, type Token, type TokenRole, type TokenScope } from "../../gen/jidoka/v1/tokens_pb";
import { errorText, useAction, useEndSession, useRetry, useRevalidating, useSeed, useWrite } from "../../query";
import { sentence } from "../../settings";

type Busy = { name: string; kind: string };

export type NewToken = { name: string; role: TokenRole; scope: TokenScope };

export type Secret = { token: string; name: string; action: "created" | "regenerated" };

type Made = { secret: string; token?: Token; tokens: Token[] };

// secret lives here and not in the cache. The server keeps only its hash.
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
  const { busy, error: actionError, clearError, run } = useAction<Busy>();
  const [secret, setSecret] = useState<Secret | null>(null);

  async function write<Reply extends { tokens: Token[] }>(name: string, kind: string, request: () => Promise<Reply>, done: (reply: Reply) => void): Promise<boolean> {
    return !busy && run({ name, kind }, async () => {
      const reply = await request();
      await seed(TokenService.method.listTokens, {}, create(ListTokensResponseSchema, { tokens: reply.tokens }));
      done(reply);
    });
  }

  const reveal = (action: Secret["action"]) => (made: Made) => {
    if (made.token) setSecret({ token: made.secret, name: made.token.name, action });
  };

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
    clearError,
    create: (body: NewToken) => write("", "create", () => createToken.mutateAsync(body), reveal("created")),
    regenerate: (name: string) => write(name, "regenerate", () => regenerateToken.mutateAsync({ name }), reveal("regenerated")),
    revoke: (name: string) => write(name, "revoke", () => revokeToken.mutateAsync({ name }), () => {
      // Revoking the token this browser signed in with ends its session.
      if (tokens?.some(token => token.name === name && token.current)) endSession();
      setSecret(current => (current?.name === name ? null : current));
    }),
  };
}

export type Tokens = ReturnType<typeof useTokens>;
