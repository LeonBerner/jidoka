import { expect, onTestFinished, test } from "vitest";
import React from "react";
import { RunnersPage } from "@/runners/runners-page";
import { authStatus, getSetup, IdentityService, JobService, me, runner, RunnerService, runQueue, SetupService, UserRole } from "./test-fixtures";
import { mockApi } from "./test-api";
import { buttonNamed, click, eventually, openApp, query, render } from "./test-dom";

test("Runners: removing an offline runner asks first, then drops it from the fleet", async () => {
  let runners = [
    runner({ name: "laptop", kind: "local", lastContact: new Date().toISOString(), jobs: [] }),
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
  // The whole value, up to the next line, so an origin that only starts like this one does not pass.
  const controlPlane = `control_plane: ${window.location.origin}\ntoken_file:`;
  expect(panel.textContent).toContain(controlPlane);
  expect(panel.textContent).toMatch(/jidoka runner start/);

  const copyYamlBtn = query('button[aria-label="Copy runner.yaml"]', panel);
  const copyStartBtn = query('button[aria-label="Copy start command"]', panel);
  expect(copyYamlBtn).toBeTruthy();
  expect(copyStartBtn).toBeTruthy();
  await click(copyYamlBtn);
  await click(copyStartBtn);
  expect(copied.length).toBe(2);
  expect(copied[0]).toContain(controlPlane);
  expect(copied[1]).toBe("jidoka runner start");
  expect(copyYamlBtn.getAttribute("aria-label")).toBe("Copied");
  expect(copyStartBtn.getAttribute("aria-label")).toBe("Copied");

  // Non-admin roles (member, viewer) must not see dead-end #/settings/tokens link.
  for (const role of [UserRole.MEMBER, UserRole.VIEWER]) {
    await render(React.createElement(RunnersPage, { runners: [], queue: runQueue({ waiting: 0 }), loaded: true, role }));
    const nonAdminPanel = query('[data-slot="empty-state"]');
    expect(nonAdminPanel).toBeTruthy();
    expect(nonAdminPanel.querySelector('a[href="#/settings/tokens"]'), `${UserRole[role]} must not see admin-only Tokens link`).toBe(null);
    expect(nonAdminPanel.textContent).toMatch(/Ask an admin/);
  }
});
