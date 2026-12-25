import { expect, test } from "vitest";
import React from "react";
import { GitHubPage } from "./github-page";
import * as c from "@/testing/fixtures";
import { connectFailure, mockApi } from "@/testing/api";
import { click, eventually, query, render } from "@/testing/dom";

test("GitHub says why its settings did not load, and Retry loads them", async () => {
  let calls = 0;
  mockApi().on(c.SetupService.method.getGitHubSettings, () => {
    calls += 1;
    if (calls === 1) return connectFailure("internal", "github unavailable");
    return c.githubSettings({ handle: "bot" });
  });

  await render(React.createElement(GitHubPage));
  await eventually(() => expect(document.querySelector('[data-slot="error-banner"][role="alert"]')?.textContent || "").toMatch(/Github unavailable\./));
  await click(query('[data-slot="error-banner"] button'));
  await eventually(() => expect(document.querySelector('[data-slot="error-banner"]')).toBe(null));
  expect(query("[data-github-connection]").textContent, "the retry loads the page").toMatch(/bot/);
});
