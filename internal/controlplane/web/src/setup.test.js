import assert from "node:assert/strict";
import test from "node:test";
import React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { testVite } from "./test-vite.js";
import { contract } from "./test-fixtures.js";

const { FactoryFileStatus, ProjectSource, setupPage } = await contract();
const { factoryUpdates, missingSteps, repoName, settingsNeedAttention, setupLine, shouldOpenSetup } = await (await testVite()).ssrLoadModule("/src/setup.ts");

const checks = (...states) => setupPage({ checks: states.map(([name, ok, required = true]) => ({ name, ok, required })) });

async function loadSetupPage(context) {
  const server = await testVite();
  const [overview, projects] = await Promise.all([server.ssrLoadModule("/src/settings/overview.tsx"), server.ssrLoadModule("/src/settings/projects.tsx")]);
  return { ...overview, ...projects };
}

test("only required checks that fail are missing", () => {
  const setup = checks(["GitHub", true], ["Runner", false], ["Linear", false, false]);
  assert.deepEqual(missingSteps(setup).map(check => check.name), ["Runner"]);
  assert.equal(setupLine(setup), "1 of 2 required steps are done");
  assert.equal(setupLine(checks(["GitHub", true], ["Linear", false, false])), "Jidoka is ready to take jobs");
});

test("a pasted link becomes owner/name on GitHub and host/owner/name elsewhere", () => {
  assert.equal(repoName(" https://github.com/owner/repo/ "), "owner/repo");
  assert.equal(repoName("owner/repo.git"), "owner/repo");
  assert.equal(repoName("owner/my.repo"), "owner/my.repo");
  assert.equal(repoName("github.com/owner/repo"), "owner/repo");
  assert.equal(repoName("https://Git.Example.com/team/app.git"), "git.example.com/team/app");
  assert.equal(repoName("git.example.com:3000/team/app"), "git.example.com:3000/team/app");
  for (const bad of ["", "owner", "owner/", "a/b/c", "owner/re po", "ftp://git.example.com/team/app"]) assert.equal(repoName(bad), "", bad);
});

test("a new install opens on setup, but a deep link stays where it points", () => {
  const unready = checks(["Runner", false]);
  assert.equal(shouldOpenSetup(unready, ""), true);
  assert.equal(shouldOpenSetup(unready, "#/dashboard"), true);
  assert.equal(shouldOpenSetup(unready, "#/jobs/t_1"), false);
  assert.equal(shouldOpenSetup(checks(["Runner", true]), ""), false);
});

test("out-of-date factory files mark Settings as needing attention without hijacking the start page", () => {
  const ready = setupPage({ checks: [{ name: "Runner", ok: true, required: true }], factoryUpdates: [{ path: "scripts/publish.sh", status: FactoryFileStatus.OUTDATED }] });
  assert.equal(factoryUpdates(ready).length, 1);
  assert.equal(settingsNeedAttention(ready), true);
  assert.equal(shouldOpenSetup(ready, "#/dashboard"), false);
  assert.equal(settingsNeedAttention(checks(["Runner", true])), false);
});

test("OverviewPage and ProjectsPage render immediately from initial setup and show layout-matched skeletons on cold load", async context => {
  const { OverviewPage, ProjectsPage } = await loadSetupPage(context);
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
  assert.match(coldOverview, /data-settings-sub="true" aria-hidden="true"[^>]*><span data-slot="skeleton"/);
  assert.match(coldOverview, /data-settings-skeleton="true" role="status" aria-busy="true"/);
  assert.match(coldOverview, /<span class="sr-only">Checking setup<\/span>/);
  assert.equal(coldOverview.match(/data-skeleton-row/g).length, 4);

  const coldProjects = renderToStaticMarkup(React.createElement(ProjectsPage, { onSignedOut: () => {} }));
  assert.match(coldProjects, /data-settings-sub="true" aria-hidden="true"[^>]*><span data-slot="skeleton"/);
  assert.match(coldProjects, /data-settings-skeleton="true" role="status" aria-busy="true"/);
  assert.match(coldProjects, /<span class="sr-only">Loading projects<\/span>/);

  // Warm loads with initial setup render checklist and projects immediately without skeletons.
  const warmOverview = renderToStaticMarkup(React.createElement(OverviewPage, { setup: initialSetup, onSignedOut: () => {} }));
  assert.match(warmOverview, /Jidoka is ready to take jobs</);
  assert.match(warmOverview, /Connected as jidoka-bot/);
  assert.match(warmOverview, /data-setup-ready/);
  assert.match(warmOverview, /role="progressbar" aria-label="Required setup steps" aria-valuemin="0" aria-valuemax="2" aria-valuenow="2"/);
  assert.match(warmOverview, /href="#\/new"[^>]*>.*Start your first job/);
  assert.doesNotMatch(warmOverview, /data-settings-skeleton/);
  assert.doesNotMatch(warmOverview, /Checking setup/);
  assert.doesNotMatch(warmOverview, /aria-current="step"/, "nothing is next once setup is ready");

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
  assert.doesNotMatch(unreadyOverview, /data-setup-ready/);
  assert.doesNotMatch(unreadyOverview, /Start your first job/);
  assert.match(unreadyOverview, /aria-valuenow="1"[^>]*aria-valuetext="1 of 3 required steps are done"/);
  assert.match(unreadyOverview, /data-setup-next[^>]*>.*Next step: Runner.*Start one with jidoka runner start\..*href="#\/runners"[^>]*>Open Runners/);
  assert.match(unreadyOverview, /data-setup-check="Runner" aria-current="step"/);
  assert.equal(unreadyOverview.match(/aria-current="step"/g).length, 1, "one step is next");
  assert.match(unreadyOverview, /id="setup-required".*GitHub.*Runner.*Projects.*id="setup-optional".*Linear/, "required steps come first, optional after");
  assert.match(unreadyOverview, /data-setup-check="Projects"[^>]*>.*?Needed/);
  assert.match(unreadyOverview, /data-setup-check="Linear"[^>]*>.*?Not set up/);

  const warmProjects = renderToStaticMarkup(React.createElement(ProjectsPage, { setup: initialSetup, onSignedOut: () => {} }));
  assert.match(warmProjects, /1 repository connected</);
  assert.match(warmProjects, /data-project="owner\/web"/);
  assert.match(warmProjects, /aria-label="Remove owner\/web"/);
  assert.match(warmProjects, /href="https:\/\/github.com\/apps\/jidokaagent\/installations\/new" target="_blank"/);
  assert.doesNotMatch(warmProjects, /data-settings-skeleton/);
  assert.doesNotMatch(warmProjects, /Loading projects/);
});

test("the next setup step is the first missing required check, then anything out of date, never an optional one", async context => {
  const { nextStep, projectsLine } = await loadSetupPage(context);
  const github = { name: "GitHub", ok: true, required: true };
  const runner = { name: "Runner", ok: false, required: true };
  const factory = { name: "Factory", ok: false, required: false, warning: true };
  const linear = { name: "Linear", ok: false, required: false };
  assert.equal(nextStep([github, factory, runner, linear]), runner);
  assert.equal(nextStep([github, linear, factory]), factory);
  assert.equal(nextStep([github, linear]), null);
  assert.equal(nextStep(), null);
  assert.equal(projectsLine(0), "No repository is connected yet");
  assert.equal(projectsLine(1), "1 repository connected");
  assert.equal(projectsLine(3), "3 repositories connected");
});
