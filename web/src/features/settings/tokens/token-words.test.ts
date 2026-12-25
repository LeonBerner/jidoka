import { expect, test } from "vitest";
import { apiToken, TokenRole, TokenScope } from "@/testing/fixtures";
import { regenerateConsequence, revokeConsequence, roleLabel, scopeLabel, tokenKind, tokenKinds, tokenLine, tokenPrefixLabel, validateTokenName } from "./token-words";

test("regenerating and revoking a token each say what stops working", () => {
  const { OPERATOR, RUNNER } = TokenRole;
  expect(regenerateConsequence(apiToken({ name: "alice", role: OPERATOR, current: true }))).toBe("Your old token stops working. This browser stays signed in.");
  expect(regenerateConsequence(apiToken({ name: "mac-mini", role: RUNNER }))).toBe("Its old token stops working, so the runner stops until it has the new one");
  expect(regenerateConsequence(apiToken({ name: "grafana", role: OPERATOR, scope: TokenScope.READ }))).toBe("Its old token stops working. Whatever uses it needs the new one.");
  expect(revokeConsequence(apiToken({ name: "alice", role: OPERATOR, current: true }))).toBe("This signs you out, and the token can’t be brought back");
  expect(revokeConsequence(apiToken({ name: "mac-mini", role: RUNNER }))).toBe("Its runner stops taking jobs, and the token can’t be brought back");
  expect(revokeConsequence(apiToken({ name: "deploy-bot", role: OPERATOR, scope: TokenScope.RUN }))).toBe("Its API and MCP access ends, and the token can’t be brought back");
  expect(revokeConsequence(apiToken({ name: "helper", role: TokenRole.FORGE }))).toBe("Its agent can’t read repositories any more, and the token can’t be brought back");
  expect(revokeConsequence(apiToken({ name: "octo", role: OPERATOR }))).toBe("Its sign-ins end, and the token can’t be brought back");
});

test("roles, scopes and token counts read as words", () => {
  expect(roleLabel(TokenRole.OPERATOR, TokenScope.FULL)[0]).toBe("Person");
  expect(roleLabel(TokenRole.OPERATOR, TokenScope.RUN)[0]).toBe("Bot");
  expect(roleLabel(TokenRole.OPERATOR, TokenScope.READ)[0]).toBe("Bot");
  expect(roleLabel(TokenRole.RUNNER)[0]).toBe("Runner");
  expect(roleLabel(TokenRole.FORGE)[0]).toBe("Forge access");
  expect(roleLabel(TokenRole.ANY, TokenScope.FULL)[0]).toBe("Person and runner");
  expect(scopeLabel(TokenScope.FULL)).toBe(null);
  expect(scopeLabel(TokenScope.UNSPECIFIED)).toBe(null);
  expect(scopeLabel(TokenScope.RUN)?.[0]).toBe("Runs jobs");
  expect(scopeLabel(TokenScope.READ)?.[0]).toBe("Read only");
  expect(tokenKinds.map(k => k.label)).toStrictEqual([
    "Person (full access)",
    "Bot that runs jobs (MCP and API)",
    "Bot that reads (MCP and API)",
    "Runner",
  ]);
  for (const kind of tokenKinds) expect(`${kind.label} ${kind.hint}`, "no em or en dashes in copy").not.toMatch(/[—–]/);
  expect(tokenKinds.map(kind => [kind.role, kind.scope])).toStrictEqual([
    [TokenRole.OPERATOR, TokenScope.FULL],
    [TokenRole.OPERATOR, TokenScope.RUN],
    [TokenRole.OPERATOR, TokenScope.READ],
    [TokenRole.RUNNER, TokenScope.UNSPECIFIED],
  ]);
  expect(tokenKind("operator:run")).toStrictEqual(tokenKinds[1]);
  expect(tokenKind("operator:read")).toStrictEqual(tokenKinds[2]);
  expect(tokenKind("unknown")).toStrictEqual(tokenKinds[0]);
  expect(tokenLine([apiToken(), apiToken()])).toBe("2 active tokens.");
  expect(tokenLine([apiToken(), apiToken({ revokedAt: "2026-11-20T00:00:00Z" })])).toBe("1 active token, 1 revoked.");
  expect(tokenPrefixLabel("mch_ab12")).toBe("mch_ab12…");
  expect(tokenPrefixLabel("")).toBe("No prefix");
  expect(validateTokenName("  octo  ")).toStrictEqual({ name: "octo", error: "" });
  expect(validateTokenName("   ")).toStrictEqual({ name: "", error: "" });
  expect(validateTokenName("a/b")).toStrictEqual({ name: "a/b", error: "Token names cannot contain /." });
});
