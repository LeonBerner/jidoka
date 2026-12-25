import { expect, test } from "vitest";
import * as c from "@/testing/fixtures";
import { mockApi } from "@/testing/api";
import { buttonNamed, click, deferred, eventually, openApp, query, queryAll } from "@/testing/dom";
import { act } from "react";

test("Sign Out button disables and shows spinner while signing out", async () => {
  const signOut = deferred<c.SignOutResponse>();
  mockApi()
    .on(c.IdentityService.method.getAuthStatus, () => c.authStatus())
    .on(c.IdentityService.method.getMe, () => c.me())
    .on(c.SetupService.method.getSetup, () => c.getSetup())
    .on(c.RunnerService.method.listRunners, () => ({ runners: [], queue: { waiting: 0 } }))
    .on(c.IdentityService.method.signOut, () => signOut.promise);
  await openApp("#/runners");

  await eventually(() => buttonNamed("Sign out"));
  const signOutBtn = buttonNamed("Sign out");
  await click(signOutBtn);
  expect(signOutBtn.disabled, "Sign out button disabled while request is in flight").toBe(true);
  expect(signOutBtn.getAttribute("aria-busy")).toBe("true");
  expect(signOutBtn.textContent).toMatch(/Signing out/);
  expect(signOutBtn.querySelector(".animate-spin-running, [class*=animate-spin-running]"), "expected spinner on Sign out button").toBeTruthy();
  const iconOnly = document.querySelector<HTMLButtonElement>('button[aria-label="Signing out"]');
  expect(iconOnly?.disabled, "the phone's icon button says it is signing out too").toBe(true);

  signOut.resolve(c.create(c.SignOutResponseSchema, {}));
  await eventually(() => expect(document.querySelector("[data-sign-in]")).toBeTruthy());
});

test("a person the proxy signed in is offered no Sign out", async () => {
  mockApi()
    .on(c.IdentityService.method.getAuthStatus, () => c.authStatus())
    .on(c.IdentityService.method.getMe, () => c.me({ authMethod: c.AuthMethod.PROXY, user: { id: "usr_1", githubLogin: "boss" } }))
    .on(c.SetupService.method.getSetup, () => c.getSetup())
    .on(c.RunnerService.method.listRunners, () => ({ runners: [], queue: { waiting: 0 } }));
  await openApp("#/runners");

  await eventually(() => query("[data-sidebar-user]"));
  expect(query("[data-sidebar-user]").textContent).toMatch(/@boss/);
  expect(queryAll("button").filter(button => /Sign out/.test(button.textContent ?? "") || button.getAttribute("aria-label") === "Sign out")).toStrictEqual([]);
});

const { IdentityService, JobService, RunnerService, SetupService } = c;

test("App boot renders a layout-matched shell skeleton instead of a blank screen while checking session", async () => {
  const authStatus = deferred<c.GetAuthStatusResponse>();
  const who = deferred<c.GetMeResponse>();
  const api = mockApi()
    .on(IdentityService.method.getAuthStatus, () => authStatus.promise)
    .on(IdentityService.method.getMe, () => who.promise)
    .on(SetupService.method.getSetup, () => c.getSetup())
    .on(RunnerService.method.listRunners, () => ({ runners: [], queue: { waiting: 0 } }))
    .on(JobService.method.listJobs, () => c.listJobs({ doneTotal: 0 }));

  await openApp("#/jobs");

  const booting = () => document.querySelector('[role="status"][aria-busy="true"]');
  await eventually(() => expect(booting()?.textContent || "").toMatch(/Loading Jidoka/));
  expect(document.querySelector('[data-slot="brand"]'), "the shell's mark shows while booting").toBeTruthy();
  expect(document.querySelectorAll('[data-slot="skeleton"]').length > 5).toBeTruthy();
  expect(document.querySelector("#token")).toBe(null);

  await act(async () => authStatus.resolve(c.authStatus()));
  await eventually(() => expect(api.calls(IdentityService.method.getMe), "who it is is asked for").toHaveLength(1));
  expect(booting()?.textContent || "").toMatch(/Loading Jidoka/);
  expect(document.querySelector("[data-sign-in]"), "the sign-in screen does not flash by").toBe(null);

  await act(async () => who.resolve(c.me()));
  await eventually(() => expect(document.querySelector("h1")?.textContent).toBe("Jobs"));
  expect(booting()).toBe(null);
});
