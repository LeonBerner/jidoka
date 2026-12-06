import { expect, test } from "vitest";
import React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { create, FactoryFileStatus, SetupCheckSchema, ProjectSource, setupPage } from "./test-fixtures";

import { factoryUpdates, missingSteps, repoName, settingsNeedAttention, setupLine, shouldOpenSetup } from "@/setup";

const checks = (...states: [string, boolean, boolean?][]) => setupPage({ checks: states.map(([name, ok, required = true]) => ({ name, ok, required })) });

async function loadSetupPage() {
  const [overview, projects] = await Promise.all([(await import("@/settings/overview")), (await import("@/settings/projects"))]);
  return { ...overview, ...projects };
}

test("only required checks that fail are missing", () => {
  const setup = checks(["GitHub", true], ["Runner", false], ["Linear", false, false]);
  expect(missingSteps(setup).map(check => check.name)).toStrictEqual(["Runner"]);
  expect(setupLine(setup)).toBe("1 of 2 required steps are done");
  expect(setupLine(checks(["GitHub", true], ["Linear", false, false]))).toBe("Jidoka is ready to take jobs");
});

test("a pasted link becomes owner/name on GitHub and host/owner/name elsewhere", () => {
  expect(repoName(" https://github.com/owner/repo/ ")).toBe("owner/repo");
  expect(repoName("owner/repo.git")).toBe("owner/repo");
  expect(repoName("owner/my.repo")).toBe("owner/my.repo");
  expect(repoName("github.com/owner/repo")).toBe("owner/repo");
  expect(repoName("https://Git.Example.com/team/app.git")).toBe("git.example.com/team/app");
  expect(repoName("git.example.com:3000/team/app")).toBe("git.example.com:3000/team/app");
  for (const bad of ["", "owner", "owner/", "a/b/c", "owner/re po", "ftp://git.example.com/team/app"]) expect(repoName(bad), bad).toBe("");
});

test("a new install opens on setup, but a deep link stays where it points", () => {
  const unready = checks(["Runner", false]);
  expect(shouldOpenSetup(unready, "")).toBe(true);
  expect(shouldOpenSetup(unready, "#/dashboard")).toBe(true);
  expect(shouldOpenSetup(unready, "#/jobs/t_1")).toBe(false);
  expect(shouldOpenSetup(checks(["Runner", true]), "")).toBe(false);
});

test("out-of-date factory files mark Settings as needing attention without hijacking the start page", () => {
  const ready = setupPage({ checks: [{ name: "Runner", ok: true, required: true }], factoryUpdates: [{ path: "scripts/publish.sh", status: FactoryFileStatus.OUTDATED }] });
  expect(factoryUpdates(ready).length).toBe(1);
  expect(settingsNeedAttention(ready)).toBe(true);
  expect(shouldOpenSetup(ready, "#/dashboard")).toBe(false);
  expect(settingsNeedAttention(checks(["Runner", true]))).toBe(false);
});

test("OverviewPage and ProjectsPage render immediately from initial setup and show layout-matched skeletons on cold load", async context => {
  const { OverviewPage, ProjectsPage } = await loadSetupPage();
  const initialSetup = setupPage({
    ready: true,
    checks: [
      { name: "GitHub", ok: true, required: true, detail: "Connected as jidoka-bot" },
      { name: "Runner", ok: true, required: true, detail: "1 runner online" },
    ],
    projects: [{ repository: "owner/web", source: ProjectSource.APP, addedBy: "alice" }],
    installUrl: "https://github.com/apps/jidokaagent/installations/new",
  });

  // Cold loads show skeletons in the page's shape, with a status for screen
  // readers, and hold the line under the title.
  const coldOverview = renderToStaticMarkup(React.createElement(OverviewPage, { onSignedOut: () => {} }));
  expect(coldOverview).toMatch(/data-settings-sub="true" aria-hidden="true"[^>]*><span data-slot="skeleton"/);
  expect(coldOverview).toMatch(/data-settings-skeleton="true" role="status" aria-busy="true"/);
  expect(coldOverview).toMatch(/<span class="sr-only">Checking setup<\/span>/);
  expect(coldOverview.match(/data-skeleton-row/g)?.length).toBe(4);

  const coldProjects = renderToStaticMarkup(React.createElement(ProjectsPage, { onSignedOut: () => {} }));
  expect(coldProjects).toMatch(/data-settings-sub="true" aria-hidden="true"[^>]*><span data-slot="skeleton"/);
  expect(coldProjects).toMatch(/data-settings-skeleton="true" role="status" aria-busy="true"/);
  expect(coldProjects).toMatch(/<span class="sr-only">Loading projects<\/span>/);

  // Warm loads with initial setup render checklist and projects immediately without skeletons.
  const warmOverview = renderToStaticMarkup(React.createElement(OverviewPage, { setup: initialSetup, onSignedOut: () => {} }));
  expect(warmOverview).toMatch(/Jidoka is ready to take jobs</);
  expect(warmOverview).toMatch(/Connected as jidoka-bot/);
  expect(warmOverview).toMatch(/data-setup-ready/);
  expect(warmOverview).toMatch(/role="progressbar" aria-label="Required setup steps" aria-valuemin="0" aria-valuemax="2" aria-valuenow="2"/);
  expect(warmOverview).toMatch(/href="#\/new"[^>]*>.*Start your first job/);
  expect(warmOverview).not.toMatch(/data-settings-skeleton/);
  expect(warmOverview).not.toMatch(/Checking setup/);
  expect(warmOverview, "nothing is next once setup is ready").not.toMatch(/aria-current="step"/);

  // Unready setup hides the Start your first job CTA and leads with the next step.
  const unreadyOverview = renderToStaticMarkup(React.createElement(OverviewPage, {
    setup: setupPage({
      ready: false,
      checks: [
        { name: "GitHub", ok: true, required: true, detail: "Connected as jidoka-bot." },
        { name: "Linear", ok: false, required: false, detail: "Off. This is optional.", fix: "Set linear.teams." },
        { name: "Runner", ok: false, required: true, detail: "No runner has connected yet.", fix: "Start one with jidoka runner start." },
        { name: "Projects", ok: false, required: true, detail: "No repository is connected yet" },
      ],
      projects: [],
    }),
    onSignedOut: () => {},
  }));
  expect(unreadyOverview).not.toMatch(/data-setup-ready/);
  expect(unreadyOverview).not.toMatch(/Start your first job/);
  expect(unreadyOverview).toMatch(/aria-valuenow="1"[^>]*aria-valuetext="1 of 3 required steps are done"/);
  expect(unreadyOverview).toMatch(/data-setup-next[^>]*>.*Next step: Runner.*Start one with jidoka runner start\..*href="#\/runners"[^>]*>Open Runners/);
  expect(unreadyOverview).toMatch(/data-setup-check="Runner" aria-current="step"/);
  expect(unreadyOverview.match(/aria-current="step"/g)?.length, "one step is next").toBe(1);
  expect(unreadyOverview, "required steps come first, optional after").toMatch(/id="setup-required".*GitHub.*Runner.*Projects.*id="setup-optional".*Linear/);
  expect(unreadyOverview).toMatch(/data-setup-check="Projects"[^>]*>.*?Needed/);
  expect(unreadyOverview).toMatch(/data-setup-check="Linear"[^>]*>.*?Not set up/);

  const warmProjects = renderToStaticMarkup(React.createElement(ProjectsPage, { setup: initialSetup, onSignedOut: () => {} }));
  expect(warmProjects).toMatch(/1 repository connected</);
  expect(warmProjects).toMatch(/data-project="owner\/web"/);
  expect(warmProjects).toMatch(/aria-label="Remove owner\/web"/);
  expect(warmProjects).toMatch(/href="https:\/\/github.com\/apps\/jidokaagent\/installations\/new" target="_blank"/);
  expect(warmProjects).not.toMatch(/data-settings-skeleton/);
  expect(warmProjects).not.toMatch(/Loading projects/);
});

test("the next setup step is the first missing required check, then anything out of date, never an optional one", async context => {
  const { nextStep, projectsLine } = await loadSetupPage();
  const github = create(SetupCheckSchema, { name: "GitHub", ok: true, required: true });
  const runner = create(SetupCheckSchema, { name: "Runner", ok: false, required: true });
  const factory = create(SetupCheckSchema, { name: "Factory", ok: false, required: false, warning: true });
  const linear = create(SetupCheckSchema, { name: "Linear", ok: false, required: false });
  expect(nextStep([github, factory, runner, linear])).toBe(runner);
  expect(nextStep([github, linear, factory])).toBe(factory);
  expect(nextStep([github, linear])).toBe(null);
  expect(nextStep()).toBe(null);
  expect(projectsLine(0)).toBe("No repository is connected yet");
  expect(projectsLine(1)).toBe("1 repository connected");
  expect(projectsLine(3)).toBe("3 repositories connected");
});
