import { expect, test } from "vitest";
import React, { act } from "react";
import { ProjectsPage, projectsLine } from "./projects";
import * as c from "@/testing/fixtures";
import { SetupService, ProjectSource, setupPage } from "@/testing/fixtures";
import { connectFailure, mockApi } from "@/testing/api";
import { active, buttonNamed, click, deferred, eventually, press, query, render, setValue, unmount, visit, staticHtml } from "@/testing/dom";

test("ProjectsPage disables sibling inputs with spinners during add/remove and retries failed load", async () => {
  let setupCalls = 0;
  const addProject = deferred<c.AddProjectResponse>();
  const removeProject = deferred<c.RemoveProjectResponse>();
  const setupOf = (projects: string[]) => c.setupPage({ ready: true, projects: projects.map(repository => ({ repository, source: c.ProjectSource.APP, addedBy: "alice" })) });
  const setupData = setupOf(["owner/app"]);
  mockApi()
    .on(c.SetupService.method.getSetup, () => {
      setupCalls += 1;
      if (setupCalls === 1) return connectFailure("internal", "setup unavailable");
      return { setup: setupData };
    })
    .on(c.SetupService.method.addProject, () => addProject.promise)
    .on(c.SetupService.method.removeProject, () => removeProject.promise);

  visit("#/settings/projects");
  await render(React.createElement(ProjectsPage));
  const banner = () => document.querySelector('[data-slot="error-banner"][role="alert"]');
  await eventually(() => {
    expect(banner(), "expected an error banner on Projects load failure").toBeTruthy();
    expect(banner()?.textContent).toMatch(/Setup unavailable\./);
  });
  await click(query('[data-slot="error-banner"][role="alert"] button'));
  await eventually(() => expect(document.querySelector("#project-repo")).toBeTruthy());

  await setValue(query<HTMLInputElement>("#project-repo"), "owner/new");
  const addBtn = query<HTMLButtonElement>('form[data-project-add] button[type="submit"]');
  await click(addBtn);
  expect(query<HTMLInputElement>("#project-repo").disabled, "repo input disabled while adding").toBe(true);
  expect(query<HTMLButtonElement>('[aria-label="Remove owner/app"]').disabled).toBe(true);
  expect(addBtn.textContent).toMatch(/Adding/);
  expect(addBtn.getAttribute("aria-busy")).toBe("true");
  expect(addBtn.querySelector("svg.lucide-loader-circle"), "expected spinner on Add button").toBeTruthy();

  addProject.resolve(c.create(c.AddProjectResponseSchema, { setup: setupOf(["owner/app", "owner/new"]) }));
  await eventually(() => expect(query<HTMLInputElement>("#project-repo").disabled).toBe(false));
  expect(query<HTMLInputElement>("#project-repo").value, "the field empties once the repository is added").toBe("");

  await click(query('[aria-label="Remove owner/app"]'));
  const confirm = () => document.querySelector('[role="group"][aria-label="Remove owner/app?"]');
  expect(confirm(), "remove asks before it removes").toBeTruthy();
  expect(document.activeElement?.textContent, "focus moves into the question").toBe("Keep");
  await press(active(), "Escape");
  expect(confirm()).toBe(null);
  expect(document.activeElement, "focus returns to Remove").toBe(document.querySelector('[aria-label="Remove owner/app"]'));

  await click(query('[aria-label="Remove owner/app"]'));
  const removeBtn = buttonNamed("Remove repository", query('[role="group"][aria-label="Remove owner/app?"]'));
  await click(removeBtn);
  expect(query<HTMLInputElement>("#project-repo").disabled, "repo input disabled while removing").toBe(true);
  expect(query<HTMLButtonElement>('[aria-label="Remove owner/new"]').disabled).toBe(true);
  expect(removeBtn.textContent).toMatch(/Removing/);
  expect(removeBtn.getAttribute("aria-busy")).toBe("true");
  expect(removeBtn.querySelector("svg.lucide-loader-circle"), "expected spinner on the remove button").toBeTruthy();

  removeProject.resolve(c.create(c.RemoveProjectResponseSchema, { setup: setupOf(["owner/new"]) }));
  await eventually(() => expect(document.querySelector('[data-project="owner/app"]')).toBe(null));
});

test("a project added during a Retry in flight settles it, and a later failure offers a Retry that is not stuck", async () => {
  const setupOf = (repositories: string[]) => c.setupPage({ ready: true, projects: repositories.map(repository => ({ repository, source: c.ProjectSource.APP, addedBy: "alice" })) });
  const retry = deferred<c.GetSetupResponse>();
  let setupCalls = 0;

  mockApi()
    .on(c.SetupService.method.getSetup, () => {
      setupCalls += 1;
      if (setupCalls === 1) return { setup: setupOf(["owner/app"]) };
      if (setupCalls === 2) return connectFailure("internal", "setup refresh failed");
      if (setupCalls === 3) return retry.promise;
      return connectFailure("internal", "setup still unavailable");
    })
    .on(c.SetupService.method.addProject, () => ({ setup: setupOf(["owner/app", "owner/new"]) }));

  visit("#/settings/projects");
  await render(React.createElement(ProjectsPage));
  await eventually(() => expect(document.querySelectorAll("[data-project]").length).toBe(1));
  await unmount();
  await render(React.createElement(ProjectsPage));
  const banner = () => document.querySelector('[data-slot="error-banner"][role="alert"]');
  await eventually(() => expect(banner()?.textContent || "").toMatch(/Setup refresh failed\./));
  expect(document.querySelectorAll("[data-project]").length, "the cached projects stay on screen").toBe(1);

  const retryBtn = query<HTMLButtonElement>('[data-slot="error-banner"][role="alert"] button');
  await click(retryBtn);
  expect(retryBtn.disabled).toBe(true);
  expect(retryBtn.textContent).toMatch(/Retrying/);

  await setValue(query<HTMLInputElement>("#project-repo"), "owner/new");
  await click(query('form[data-project-add] button[type="submit"]'));
  await eventually(() => expect(document.querySelectorAll("[data-project]").length).toBe(2));
  await eventually(() => expect(banner(), "the setup is fresh, so there is nothing left to retry").toBe(null));

  retry.resolve(c.create(c.GetSetupResponseSchema, { setup: setupOf(["owner/app"]) }));
  await act(async () => { await Promise.resolve(); });
  expect(document.querySelectorAll("[data-project]").length, "the late answer does not replace the setup the add returned").toBe(2);

  await unmount();
  await render(React.createElement(ProjectsPage));
  await eventually(() => expect(banner()?.textContent || "").toMatch(/Setup still unavailable\./));
  const nextRetryBtn = query<HTMLButtonElement>('[data-slot="error-banner"][role="alert"] button');
  expect(nextRetryBtn.disabled, "Retry button must not remain stuck disabled after the concurrent add").toBe(false);
  expect(nextRetryBtn.textContent).toMatch(/^Retry$/);
  expect(nextRetryBtn.getAttribute("aria-busy")).toBe(null);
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

  const coldProjects = staticHtml(React.createElement(ProjectsPage));
  expect(coldProjects).toMatch(/data-settings-sub="true" aria-hidden="true"[^>]*><span data-slot="skeleton"/);
  expect(coldProjects).toMatch(/data-settings-skeleton="true" role="status" aria-busy="true"/);
  expect(coldProjects).toMatch(/<span class="sr-only">Loading projects<\/span>/);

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
