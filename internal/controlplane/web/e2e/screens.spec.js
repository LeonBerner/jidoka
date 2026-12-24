import { fileURLToPath } from "node:url";
import { expect, test } from "@playwright/test";
import { open, settled, themes, viewports } from "./app.js";
import { changedScreen } from "./changed-screens.js";

export const screens = [
  { name: "home", hash: "#/home", themes },
  { name: "home-palette", hash: "#/home", themes, palette: true },
  { name: "insights", hash: "#/insights", themes },
  { name: "insights-7-days", hash: "#/insights", click: "7 days", shows: "[data-change] >> nth=3", themes },
  { name: "insights-90-days", hash: "#/insights", click: "90 days", themes },
  { name: "jobs", hash: "#/jobs", themes },
  { name: "job-running", hash: "#/jobs/j_running", themes },
  { name: "job-running-transcript", hash: "#/jobs/j_running", tab: "Transcript", shows: "[data-transcript]", themes },
  { name: "job-queued", hash: "#/jobs/j_queued", themes },
  { name: "job-gate", hash: "#/jobs/j_gate", themes },
  { name: "job-review", hash: "#/jobs/j_review", themes },
  { name: "job-done", hash: "#/jobs/j_done", themes },
  { name: "job-done-route", hash: "#/jobs/j_done", click: "implement", tab: "Route", shows: "[data-route]", themes },
  { name: "job-failed", hash: "#/jobs/j_failed", themes },
  { name: "push-held-home", hash: "#/home", scenario: "push-held", themes },
  { name: "push-held-job", hash: "#/jobs/j_held", scenario: "push-held", themes },
  { name: "push-held-allow", hash: "#/jobs/j_held", scenario: "push-held", click: "Allow this push", shows: "[data-allow-push-dialog]", themes },
  { name: "linked-work-gate", hash: "#/jobs/j_plan_gate", scenario: "linked-work", themes },
  { name: "linked-work", hash: "#/jobs/j_plan", scenario: "linked-work", themes },
  { name: "job-fork", hash: "#/jobs/j_fork", scenario: "fork", themes },
  { name: "job-fork-merged", hash: "#/jobs/j_first", scenario: "fork", themes },
  { name: "job-fork-start", hash: "#/jobs/j_first", scenario: "fork", click: "Fork", shows: "[data-fork-dialog]", themes },
  { name: "job-retried", hash: "#/jobs/j_retried", themes },
  { name: "job-retried-changes", hash: "#/jobs/j_retried", tab: "Changes", click: "Run 2", shows: "[data-patch]", themes },
  { name: "job-cancelled", hash: "#/jobs/j_cancelled", themes },
  { name: "job-long-output", hash: "#/jobs/j_long_output", themes },
  { name: "job-empty", hash: "#/jobs/j_fresh", themes },
  { name: "pipelines", hash: "#/pipelines", themes },
  { name: "pipelines-detail", hash: "#/pipelines", scenario: "pipelines-detail", themes },
  { name: "pipelines-outdated", hash: "#/pipelines", scenario: "factory-outdated", shows: "[data-factory-warning]", themes },
  { name: "pipelines-changes", hash: "#/pipelines", scenario: "factory-changes", themes },
  { name: "pipelines-changes-diff", hash: "#/pipelines", scenario: "factory-changes", click: "View diff", shows: "[data-factory-diff]", themes },
  { name: "pipeline", hash: "#/pipelines/default", scenario: "pipelines-detail", themes },
  { name: "pipeline-gate", hash: "#/pipelines/schema-change", scenario: "pipelines-detail", click: "Inspect step 4, approve-migration (Gate)", shows: "[data-step-inspector]", themes },
  { name: "pipeline-agent-step", hash: "#/pipelines/neon", scenario: "pipelines-detail", click: "Inspect step 2, implement (Agent)", shows: "[data-step-inspector]", themes },
  { name: "agents", hash: "#/agents", scenario: "pipelines-detail", themes },
  { name: "evals", hash: "#/evals", themes },
  { name: "evals-finished", hash: "#/evals/c41d9e0a7b2e4f6d8c0a1b3d5e7f9a2c4e6b8d0f1a3c5e7b9d2f4a6c8e0b1d3f", themes },
  { name: "evals-empty", hash: "#/evals", scenario: "empty", figure: true, themes },
  { name: "evals-run", hash: "#/evals", scenario: "factory-changes", click: "Run eval", shows: "[data-run-eval]", themes },
  { name: "automations", hash: "#/automations", themes },
  { name: "automations-run", hash: "#/automations", click: "Run nightly-e2e", shows: "#automation-run-pipeline", themes },
  { name: "automations-edit", hash: "#/automations", click: "Edit docs-sync", shows: "#automation-edit-pipeline", themes },
  { name: "automations-new", hash: "#/automations", click: "New automation", shows: "#automation-edit-pipeline", themes },
  { name: "automations-confirm", hash: "#/automations", click: "Delete docs-sync", themes },
  { name: "new-job", hash: "#/new", themes },
  { name: "new-job-invalid", hash: "#/new", click: "Start job", themes },
  { name: "runners", hash: "#/runners", themes },
  { name: "stalled-runners", hash: "#/runners", scenario: "runners-stalled", themes },
  { name: "settings-projects", hash: "#/settings/projects", themes },
  { name: "settings-integrations", hash: "#/settings/integrations", themes },
  { name: "settings-github", hash: "#/settings/integrations/github", themes },
  { name: "settings-linear", hash: "#/settings/integrations/linear", themes },
  { name: "misconfigured-settings-integrations", hash: "#/settings/integrations", scenario: "integrations-misconfigured", themes },
  { name: "misconfigured-settings-github", hash: "#/settings/integrations/github", scenario: "integrations-misconfigured", themes },
  { name: "misconfigured-settings-linear", hash: "#/settings/integrations/linear", scenario: "integrations-misconfigured", themes },
  { name: "settings-tokens", hash: "#/settings/tokens", themes },
  { name: "settings-tokens-confirm", hash: "#/settings/tokens", click: "Revoke build-02", themes },
  { name: "settings-tokens-secret", hash: "#/settings/tokens", click: ["Regenerate build-02", "Regenerate token"], shows: "[data-token-secret]", themes },
  { name: "settings-team", hash: "#/settings/team", themes },
  { name: "settings-team-confirm", hash: "#/settings/team", select: ["Role for jchen", "Admin"], themes },
  { name: "settings-account", hash: "#/settings/account", themes },
  { name: "viewer-home", hash: "#/home", scenario: "viewer", figure: true, themes },
  { name: "viewer-jobs", hash: "#/jobs", scenario: "viewer", themes },
  { name: "viewer-job-gate", hash: "#/jobs/j_gate", scenario: "viewer", themes },
  { name: "viewer-settings", hash: "#/settings/account", scenario: "viewer", themes },
  { name: "empty-home", hash: "#/home", scenario: "empty", themes },
  { name: "no-jobs-insights", hash: "#/insights", scenario: "no-jobs", figure: true, themes },
  { name: "empty-jobs", hash: "#/jobs", scenario: "empty", figure: true, themes },
  { name: "empty-automations", hash: "#/automations", scenario: "empty", figure: true, themes },
  { name: "empty-runners", hash: "#/runners", scenario: "empty", figure: true, themes },
  { name: "empty-new-job", hash: "#/new", scenario: "empty", figure: true, themes },
  { name: "empty-settings-integrations", hash: "#/settings/integrations", scenario: "empty", themes },
  { name: "empty-settings-team", hash: "#/settings/team", scenario: "empty", themes },
  { name: "empty-settings-tokens", hash: "#/settings/tokens", scenario: "no-tokens", themes },
  { name: "empty-settings-projects", hash: "#/settings/projects", scenario: "empty", figure: true, themes },
  { name: "empty-settings-github", hash: "#/settings/integrations/github", scenario: "empty", themes },
  { name: "empty-settings-linear", hash: "#/settings/integrations/linear", scenario: "empty", themes },
  { name: "empty-pipelines", hash: "#/pipelines", scenario: "no-factory", themes },
  { name: "error-home", hash: "#/home", scenario: "error" },
  { name: "error-insights", hash: "#/insights", scenario: "error", themes },
  { name: "error-jobs", hash: "#/jobs", scenario: "error", themes },
  { name: "error-job", hash: "#/jobs/j_gate", scenario: "error", failedJob: true, themes },
  { name: "error-automations", hash: "#/automations", scenario: "error", themes },
  { name: "error-runners", hash: "#/runners", scenario: "error", themes },
  { name: "error-new-job", hash: "#/new", scenario: "error", themes },
  { name: "error-settings-integrations", hash: "#/settings/integrations", scenario: "setup-error", themes },
  { name: "error-settings-projects", hash: "#/settings/projects", scenario: "setup-error", themes },
  { name: "error-settings-team", hash: "#/settings/team", scenario: "error", themes },
  { name: "error-settings-tokens", hash: "#/settings/tokens", scenario: "error", themes },
  { name: "error-settings-account", hash: "#/settings/account", scenario: "error", themes },
  { name: "error-settings-github", hash: "#/settings/integrations/github", scenario: "integrations-error", themes },
  { name: "error-settings-linear", hash: "#/settings/integrations/linear", scenario: "integrations-error", themes },
  { name: "error-pipelines", hash: "#/pipelines", scenario: "error", themes },
  { name: "sign-in", hash: "#/jobs", scenario: "signed-out", signedOut: true, figure: true, themes },
  { name: "sign-in-invite", hash: "#/invite#minv_fixture", scenario: "signed-out-invite", signedOut: true, figure: true, themes },
  { name: "empty-sign-in", hash: "#/sign-in", scenario: "signed-out-closed", signedOut: true, figure: true, themes },
  { name: "error-sign-in", hash: "#/sign-in?error=not_invited", scenario: "signed-out", signedOut: true, figure: true, themes },
  { name: "gallery", hash: "#/gallery", standalone: true, themes },
  { name: "gallery-dialog", hash: "#/gallery", standalone: true, themes, click: "Remove runner" },
  { name: "gallery-focus", hash: "#/gallery", standalone: true, themes, focus: "Pipeline settings" },
];

// The pictures of the web app on the public site. Each one is a part of a screen
// that a person can read at 640 pixels wide, so it has a narrower window than a
// baseline. `crop` lists the elements that the picture must hold.
const sitePictures = [
  { name: "job-gate", hash: "#/jobs/j_gate", width: 1350, crop: ["[data-gate]"] },
  { name: "jobs", hash: "#/jobs", width: 1040, crop: ["[data-page=jobs]"] },
  { name: "insights", hash: "#/insights", width: 1100, crop: ["[data-page=insights] > header", "[data-chart=runs]"] },
  { name: "pipelines-detail", hash: "#/pipelines/default", scenario: "pipelines-detail", width: 1180, crop: ["[data-page=pipeline] > header", 'ol[aria-label="Steps of default"]'] },
];
const siteFolder = new URL("../../../../site/src/assets/screenshots/", import.meta.url);

for (const theme of themes) {
  for (const [viewport, size] of Object.entries(viewports)) {
    test.describe(`${theme} ${viewport}`, () => {
      test.use({ viewport: size, colorScheme: theme });

      for (const screen of screens.filter(screen => (screen.themes || ["dark"]).includes(theme))) {
        test(screen.name, async ({ page }, testInfo) => {
          await open(page, screen.hash, screen);
          for (const name of [screen.click || []].flat()) await page.getByRole("button", { name }).click();
          if (screen.tab) await page.getByRole("tab", { name: screen.tab }).click();
          if (screen.open) await page.locator(screen.open).click();
          if (screen.shows) await expect(page.locator(screen.shows)).toBeVisible();
          if (screen.select) await page.getByRole("combobox", { name: screen.select[0] }).selectOption({ label: screen.select[1] });
          if (screen.palette) {
            await page.keyboard.press("Control+K");
            await expect(page.getByRole("combobox", { name: "Search pages, jobs and commands" })).toBeFocused();
            await settled(page);
          }
          if (screen.focus) {
            await page.keyboard.press("Tab");
            await page.getByRole("button", { name: screen.focus }).focus();
            await expect(page.getByRole("tooltip")).toBeVisible();
          }
          if (!screen.signedOut && !screen.failedJob && !screen.standalone) {
            await expect(page.locator(".app-main h1"), "one heading, in the page frame").toHaveCount(1);
          }
          if (!screen.standalone) {
            const figures = page.locator("[data-hairline]");
            await expect(figures, screen.figure ? "one figure" : "no figure where no list is empty").toHaveCount(screen.figure ? 1 : 0);
            if (screen.figure) {
              await expect(figures.locator("svg")).toBeVisible();
              await expect(figures).toHaveAccessibleName(/\w/);
            }
          }
          if (!(screen.overflowsOnPhone && viewport === "phone")) {
            expect(await horizontalOverflow(page), "nothing is wider than the screen").toEqual([]);
          }
          // Grow the window to the whole page, so the phone's fixed navigation
          // bar sits at the bottom of the shot instead of across the middle,
          // and on a desk the panel the page scrolls in shows all of it.
          const height = await page.evaluate(() => {
            const panel = document.querySelector(".app-main");
            return document.documentElement.scrollHeight + (panel ? panel.scrollHeight - panel.clientHeight : 0);
          });
          await page.setViewportSize({ width: size.width, height: Math.max(size.height, height) });
          const name = `${screen.name}-${viewport}-${theme}.png`;
          try {
            await expect(page).toHaveScreenshot(name, { fullPage: true });
          } catch (difference) {
            if (!process.env.E2E_WARN_ON_CHANGE) throw difference;
            testInfo.annotations.push({ type: changedScreen, description: name });
          }
        });
      }
    });
  }
}

for (const theme of themes) {
  test.describe(`site ${theme}`, () => {
    test.use({ colorScheme: theme, deviceScaleFactor: 2 });

    for (const picture of sitePictures) {
      test(picture.name, async ({ page }, testInfo) => {
        await page.setViewportSize({ width: picture.width, height: 836 });
        await open(page, picture.hash, picture);
        await expect(page.locator("[data-factory-warning]"), "no warning on the site").toHaveCount(0);
        // The page scrolls in a panel, so the window grows until the panel shows all of it.
        const hidden = await page.locator(".app-main").evaluate(panel => panel.scrollHeight - panel.clientHeight);
        await page.setViewportSize({ width: picture.width, height: 836 + hidden });
        const clip = await cropAround(page, picture.crop);
        // Only an update writes the pictures of the site. Any other run leaves its own in
        // e2e/results, and compares nothing: the baselines already find a changed screen.
        const file = `${picture.name}-${theme}.png`;
        const path = testInfo.config.updateSnapshots === "all" ? fileURLToPath(new URL(file, siteFolder)) : testInfo.outputPath(file);
        await page.screenshot({ path, clip, scale: "device", animations: "disabled", caret: "hide" });
      });
    }
  });
}

// cropAround is the smallest box of whole pixels around the elements, with a margin.
async function cropAround(page, selectors, margin = 8) {
  const boxes = [];
  for (const selector of selectors) {
    await expect(page.locator(selector)).toBeVisible();
    boxes.push(await page.locator(selector).boundingBox());
  }
  const x = Math.floor(Math.min(...boxes.map(box => box.x)) - margin);
  const y = Math.floor(Math.min(...boxes.map(box => box.y)) - margin);
  return {
    x,
    y,
    width: Math.ceil(Math.max(...boxes.map(box => box.x + box.width)) + margin) - x,
    height: Math.ceil(Math.max(...boxes.map(box => box.y + box.height)) + margin) - y,
  };
}

function horizontalOverflow(page) {
  return page.evaluate(() => {
    return [document.documentElement, document.querySelector(".app-main")].filter(Boolean).flatMap(frame => {
      if (frame.scrollWidth <= frame.clientWidth) return [];
      const edge = frame === document.documentElement ? frame.clientWidth : frame.getBoundingClientRect().left + frame.clientLeft + frame.clientWidth;
      return [...frame.querySelectorAll("*")]
        .filter(element => element.getBoundingClientRect().right > edge + 0.5)
        .slice(0, 5)
        .map(element => `${element.tagName.toLowerCase()}.${[...element.classList].join(".")}`);
    });
  });
}
