import { expect, test } from "vitest";
import { setupPage } from "@/testing/fixtures";
import { isForgeCheck, setupProblems } from "./setup";

test("a setup problem is a required check that fails or a warning, never a feature that is off", () => {
  const setup = setupPage({ checks: [
    { name: "GitHub", ok: true, required: true },
    { name: "Runner", ok: false, required: true },
    { name: "Linear", ok: false, required: false },
    { name: "Factory", ok: false, required: false, warning: true },
  ] });
  expect(setupProblems(setup).map(check => check.name)).toStrictEqual(["Runner", "Factory"]);
  expect(setupProblems(undefined)).toStrictEqual([]);
});

test("a Forgejo's check is the one named for a host", () => {
  for (const name of ["git.acme.dev", "forgejo.example.com:3000"]) expect(isForgeCheck({ name }), name).toBe(true);
  for (const name of ["GitHub", "GitHub Issues", "Runner", "Agents", "Projects", "Linear", "OpenTelemetry", "Factory"]) expect(isForgeCheck({ name }), name).toBe(false);
});
