import { expect, test } from "vitest";
import React from "react";
import { staticHtml } from "./test-dom";
import { SetupService, ProjectSource, setupPage } from "./test-fixtures";

import { isForgeCheck, repoName, setupProblems } from "@/setup";
import { ProjectsPage, projectsLine } from "@/settings/projects";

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

test("ProjectsPage renders immediately from the cached setup and shows a layout-matched skeleton on cold load", () => {
  const initialSetup = setupPage({
    ready: true,
    checks: [
      { name: "GitHub", ok: true, required: true, detail: "Connected as jidoka-bot" },
      { name: "Runner", ok: true, required: true, detail: "1 runner online" },
    ],
    projects: [{ repository: "owner/web", source: ProjectSource.APP, addedBy: "alice" }],
    installUrl: "https://github.com/apps/jidokaagent/installations/new",
  });

  // A cold load shows a skeleton in the page's shape, with a status for screen
  // readers, and holds the line under the title.
  const coldProjects = staticHtml(React.createElement(ProjectsPage));
  expect(coldProjects).toMatch(/data-settings-sub="true" aria-hidden="true"[^>]*><span data-slot="skeleton"/);
  expect(coldProjects).toMatch(/data-settings-skeleton="true" role="status" aria-busy="true"/);
  expect(coldProjects).toMatch(/<span class="sr-only">Loading projects<\/span>/);

  // A warm load, with the setup already cached, renders the projects at once.
  const warmProjects = staticHtml(React.createElement(ProjectsPage), answered => answered(SetupService.method.getSetup, { setup: initialSetup }));
  expect(warmProjects).toMatch(/1 repository connected</);
  expect(warmProjects).toMatch(/data-project="owner\/web"/);
  expect(warmProjects).toMatch(/aria-label="Remove owner\/web"/);
  expect(warmProjects).toMatch(/href="https:\/\/github.com\/apps\/jidokaagent\/installations\/new" target="_blank"/);
  expect(warmProjects).not.toMatch(/data-settings-skeleton/);
  expect(warmProjects).not.toMatch(/Loading projects/);
});

test("the projects line counts the repositories connected", () => {
  expect(projectsLine(0)).toBe("No repository is connected yet");
  expect(projectsLine(1)).toBe("1 repository connected");
  expect(projectsLine(3)).toBe("3 repositories connected");
});
