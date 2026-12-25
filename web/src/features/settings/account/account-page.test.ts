import { expect, test } from "vitest";
import React from "react";
import { AccountPage } from "./account-page";
import * as c from "@/testing/fixtures";
import { connectFailure, mockApi } from "@/testing/api";
import { click, deferred, eventually, query, queryAll, render, visit } from "@/testing/dom";

test("AccountPage retries failed session loads and locks sibling sign-out buttons with spinner", async () => {
  let sessionCalls = 0;
  const revokeSession = deferred<c.RevokeMySessionResponse>();
  const sessions = [
    c.browserSession({ id: "ses_1", userAgent: "Chrome", ipAddress: "127.0.0.1", createdAt: "2026-11-26T12:00:00Z", lastSeenAt: "2026-11-26T12:00:00Z", current: true }),
    c.browserSession({ id: "ses_2", userAgent: "Safari", ipAddress: "10.0.0.2", createdAt: "2026-11-25T12:00:00Z", lastSeenAt: "2026-11-25T12:00:00Z" }),
  ];
  mockApi()
    .on(c.IdentityService.method.listMySessions, () => {
      sessionCalls += 1;
      if (sessionCalls === 1) return connectFailure("internal", "sessions unavailable");
      return { sessions };
    })
    .on(c.IdentityService.method.revokeMySession, () => revokeSession.promise);

  visit("#/settings/account");
  await render(React.createElement(AccountPage, {
    me: c.create(c.GetMeResponseSchema, { role: c.UserRole.ADMIN, identity: { case: "user", value: { githubLogin: "boss", name: "Boss" } } }),
  }));

  await eventually(() => expect(document.querySelector('[data-slot="error-banner"][role="alert"]')?.textContent || "").toMatch(/sessions unavailable/));
  await click(query('[data-slot="error-banner"] button'));
  await eventually(() => expect(document.querySelectorAll("tr[data-session]").length).toBe(2));

  const buttons = queryAll<HTMLButtonElement>("tr[data-session] button");
  await click(buttons[1]);
  expect(buttons[0].disabled, "sibling sign-out button disabled while signing out").toBe(true);
  expect(buttons[1].disabled).toBe(true);
  expect(buttons[1].textContent).toMatch(/Signing out/);
  expect(buttons[1].getAttribute("aria-busy")).toBe("true");

  revokeSession.resolve(c.create(c.RevokeMySessionResponseSchema, {}));
  await eventually(() => expect(buttons[0].disabled).toBe(false));
});
