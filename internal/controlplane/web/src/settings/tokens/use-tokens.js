import { useState } from "react";
import { api, SignedOutError } from "../../api.js";
import { sentence } from "../../settings.js";
import { fromRoutes, useResource } from "../use-resource";

const tokenPath = name => `/api/v1/tokens/${encodeURIComponent(name)}`;

// useTokens loads the tokens and runs one change to them at a time. busy names
// the change in flight, so only its own control shows the spinner while every
// other control waits. secret is the full token the last create or regenerate
// returned: the server keeps only its hash, so it is never shown again once
// dismissed, and it lives here, not in the page cache.
export function useTokens(onSignedOut) {
  const { data, error: loadError, refreshing, retrying, retry, setData } = useResource(fromRoutes(["/api/v1/tokens"]), onSignedOut);
  const [busy, setBusy] = useState(null);
  const [actionError, setActionError] = useState("");
  const [secret, setSecret] = useState(null);
  const tokens = data ? data[0]?.tokens || [] : null;

  async function run(name, kind, request) {
    if (busy) return false;
    setBusy({ name, kind });
    setActionError("");
    try {
      const next = await request();
      if (!next) {
        onSignedOut?.();
        return false;
      }
      setData([{ tokens: next.tokens || [] }]);
      return next;
    } catch (failure) {
      if (failure instanceof SignedOutError) onSignedOut?.();
      else setActionError(sentence(failure.message));
      return false;
    } finally {
      setBusy(null);
    }
  }

  function reveal(made, action) {
    if (made) setSecret({ token: made.token, name: made.name, action });
    return Boolean(made);
  }

  return {
    tokens,
    active: tokens ? tokens.filter(token => !token.revoked_at) : null,
    revoked: tokens ? tokens.filter(token => token.revoked_at) : [],
    loadError,
    refreshing: Boolean(tokens && refreshing),
    retrying,
    retry,
    busy,
    actionError,
    secret,
    dismissSecret: () => setSecret(null),
    clearError: () => setActionError(""),
    create: async body => reveal(await run("", "create", () => api("/api/v1/tokens", { method: "POST", body })), "created"),
    regenerate: async name => reveal(await run(name, "regenerate", () => api(`${tokenPath(name)}/regenerate`, { method: "POST" })), "regenerated"),
    revoke: async name => {
      const done = Boolean(await run(name, "revoke", () => api(tokenPath(name), { method: "DELETE" })));
      if (done) setSecret(current => (current?.name === name ? null : current));
      return done;
    },
  };
}
