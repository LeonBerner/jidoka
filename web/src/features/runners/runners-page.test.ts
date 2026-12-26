import { expect, onTestFinished, test } from "vitest";
import React from "react";
import { RunnersPage } from "./runners-page";
import * as c from "@/testing/fixtures";
import { authStatus, getSetup, IdentityService, JobService, me, runner, RunnerService, runQueue, SetupService, UserRole } from "@/testing/fixtures";
import { mockApi, connectFailure } from "@/testing/api";
import { buttonNamed, click, eventually, openApp, query, render, active, deferred, visit } from "@/testing/dom";

test("Runners: removing an offline runner asks first, then drops it from the fleet", async () => {
  let runners = [
    runner({ name: "laptop", kind: "local", lastContact: new Date().toISOString(), online: true, jobs: [] }),
    runner({ name: "old-laptop", kind: "local", lastContact: "2026-01-01T00:00:00Z", jobs: [] }),
  ];
  const api = mockApi()
    .on(IdentityService.method.getAuthStatus, () => authStatus())
    .on(IdentityService.method.getMe, () => me())
    .on(SetupService.method.getSetup, () => getSetup())
    .on(JobService.method.listJobs, () => ({ doneTotal: 0 }))
    .on(RunnerService.method.listRunners, () => ({ runners, queue: { waiting: 0 } }))
    .on(RunnerService.method.removeRunner, ({ name }) => {
      runners = runners.filter(runner => runner.name !== name);
      return {};
    });
  const removed = () => api.calls(RunnerService.method.removeRunner).map(call => call.request.name);

  await openApp("#/runners");

  await eventually(() => expect(query("[data-runners-sub]").textContent).toMatch(/1 of 2 online/));
  expect(document.querySelector('[aria-label="Remove laptop"]'), "an online runner cannot be removed").toBe(null);
  await click(query('[aria-label="Remove old-laptop"]'));
  expect(removed(), "removing asks first").toStrictEqual([]);
  expect(query('[aria-label="Remove old-laptop?"]').textContent).toMatch(/comes back if it asks for work again/);
  await click(buttonNamed("Remove", query('[aria-label="Remove old-laptop?"]')));
  await eventually(() => expect(query("[data-runners-sub]").textContent).toMatch(/1 of 1 online/));
  expect(removed()).toStrictEqual(["old-laptop"]);
});

test("Runners empty state shows role-aware Tokens CTA and copyable runner.yaml and start command", async () => {
  const copied: string[] = [];
  Object.defineProperty(navigator, "clipboard", {
    configurable: true,
    value: { writeText: async (value: string) => { copied.push(value); } },
  });
  onTestFinished(() => { Reflect.deleteProperty(navigator, "clipboard"); });

  await render(React.createElement(RunnersPage, { runners: [], queue: runQueue({ waiting: 0 }), loaded: true, role: UserRole.ADMIN }));

  const panel = query('[data-slot="empty-state"]');
  expect(panel, "expected structured runners-empty panel").toBeTruthy();
  expect(panel.querySelector('a[href="#/settings/tokens"]'), "admin sees Tokens CTA").toBeTruthy();
  // The whole values, up to the next line, so an origin that only starts like this one does not pass.
  const controlPlane = `control_plane: ${window.location.origin}\ntoken_file: state/runner.token\n`;
  expect(panel.textContent).toContain(controlPlane);
  expect(panel.textContent).toContain("> ~/.tsune/state/.gitignore");
  expect(panel.textContent).toMatch(/tsune runner start/);

  const copyYamlBtn = query('button[aria-label="Copy runner.yaml"]', panel);
  const copyStartBtn = query('button[aria-label="Copy start command"]', panel);
  expect(copyYamlBtn).toBeTruthy();
  expect(copyStartBtn).toBeTruthy();
  await click(copyYamlBtn);
  await click(copyStartBtn);
  expect(copied.length).toBe(2);
  expect(copied[0]).toContain(controlPlane);
  expect(copied[1]).toBe("tsune runner start");
  expect(copyYamlBtn.getAttribute("aria-label")).toBe("Copied");
  expect(copyStartBtn.getAttribute("aria-label")).toBe("Copied");

  for (const role of [UserRole.MEMBER, UserRole.VIEWER]) {
    await render(React.createElement(RunnersPage, { runners: [], queue: runQueue({ waiting: 0 }), loaded: true, role }));
    const nonAdminPanel = query('[data-slot="empty-state"]');
    expect(nonAdminPanel).toBeTruthy();
    expect(nonAdminPanel.querySelector('a[href="#/settings/tokens"]'), `${UserRole[role]} must not see admin-only Tokens link`).toBe(null);
    expect(nonAdminPanel.textContent).toMatch(/Ask an admin/);
  }
});

test("RunnersPage keeps remove confirmation visible on error, shows spinner while removing, and retries page errors", async () => {
  const removeRunner = deferred();
  let retried = 0;
  mockApi().on(c.RunnerService.method.removeRunner, () => removeRunner.promise);

  visit("#/runners");
  await render(React.createElement(RunnersPage, {
    runners: [c.runner({ name: "old-box", kind: "local", lastContact: "2026-01-01T00:00:00Z" })],
    queue: c.runQueue({ waiting: 0 }),
    loaded: true,
    error: "runner poll failed",
    role: c.UserRole.ADMIN,
    onRetry: async () => { retried += 1; },
  }));

  const banner = document.querySelector('[data-page="runners"] [data-slot="error-banner"][role="alert"]');
  expect(banner, "expected an error banner on RunnersPage").toBeTruthy();
  expect(banner?.textContent).toMatch(/runner poll failed/);
  await click(query('[data-page="runners"] [data-slot="error-banner"][role="alert"] button'));
  expect(retried).toBe(1);

  await click(query('[aria-label="Remove old-box"]'));
  const confirmGroup = query('[aria-label="Remove old-box?"]');
  const keepBtn = buttonNamed("Keep", confirmGroup);
  const removeBtn = buttonNamed("Remove", confirmGroup);
  await click(removeBtn);

  expect(keepBtn.disabled).toBe(true);
  expect(removeBtn.disabled).toBe(true);
  expect(removeBtn.textContent).toMatch(/Removing/);
  expect(removeBtn.querySelector("svg[class*=animate-spin-running]"), "expected spinner on Remove runner confirm button").toBeTruthy();

  removeRunner.resolve(connectFailure("failed_precondition", "runner has active lease"));
  await eventually(() => expect(removeBtn.disabled).toBe(false));
  expect(document.querySelector('[aria-label="Remove old-box?"]'), "confirm controls must stay visible after remove error").toBeTruthy();
  expect(query('[data-runner-actions] [role="alert"]').textContent).toMatch(/Runner has active lease\./);
});

test("Runners holds the place of its subtitle and its cards on a cold load", async () => {
  await render(React.createElement(RunnersPage, { runners: [], queue: undefined, loaded: false, error: "" }));
  expect(document.querySelector("[data-runners-sub] [data-slot=skeleton]"), "Runners reserves subtitle geometry during cold load").toBeTruthy();
  expect(document.querySelector("[data-runners-skeleton][role='status'][aria-busy='true']")).toBeTruthy();
  expect(document.querySelectorAll("[data-runners-skeleton] [data-skeleton-card]").length).toBe(3);
  expect(document.querySelector("p.page-note[role='status']")).toBe(null);
});
