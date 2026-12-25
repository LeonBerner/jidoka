import { expect, test } from "vitest";
import { setupPage } from "@/testing/fixtures";
import { isForgeCheck, repoName, setupProblems } from "./setup";

test("a pasted link becomes owner/name on GitHub and host/owner/name elsewhere", () => {
  expect(repoName(" https://github.com/owner/repo/ ")).toBe("owner/repo");
  expect(repoName("owner/repo.git")).toBe("owner/repo");
  expect(repoName("owner/my.repo")).toBe("owner/my.repo");
  expect(repoName("github.com/owner/repo")).toBe("owner/repo");
  expect(repoName("https://Git.Example.com/team/app.git")).toBe("git.example.com/team/app");
  expect(repoName("git.example.com:3000/team/app")).toBe("git.example.com:3000/team/app");
  for (const bad of ["", "owner", "owner/", "a/b/c", "owner/re po", "ftp://git.example.com/team/app"]) expect(repoName(bad), bad).toBe("");
});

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
