// Every screen, at every viewport and theme, against fixture data. Each
// screenshot is compared with the committed baseline in e2e/screenshots/.
import { expect, test } from "@playwright/test";
import { open, settled, themes, viewports } from "./app.js";

const listView = { "jidoka-jobs-view": "list" };

// screens names every route and the fixture state it is shown in. The name is
// the baseline's file name. themes lists the themes a screen is shot in, dark
// alone unless given. A standalone screen has no app shell around it. figure
// marks the screens that show a Hairline figure: empty states and sign-in.
// click names a button to press first, or several, pressed in turn; shows
// is a selector the page must then show before it is shot. open names an
// element to click, such as the summary of a disclosure.
// Every other screen has data, and must show none.
export const screens = [
  // The shell is in every shot. Home shows the inbox and Insights the
  // dashboard until their own screens land.
  { name: "home", hash: "#/home", themes },
  { name: "home-palette", hash: "#/home", themes, palette: true },
  { name: "insights", hash: "#/insights", themes },
  { name: "insights-models", hash: "#/insights", tab: "Models", themes },
  { name: "insights-spending", hash: "#/insights", tab: "Spending", themes },
  { name: "jobs-board", hash: "#/jobs", themes },
  { name: "jobs-list", hash: "#/jobs", storage: listView, themes },
  // Job detail is on the tokens, so every state of it is shot in both themes.
  { name: "job-running", hash: "#/jobs/j_running", themes },
  { name: "job-queued", hash: "#/jobs/j_queued", themes },
  { name: "job-gate", hash: "#/jobs/j_gate", themes },
  { name: "job-review", hash: "#/jobs/j_review", themes },
  { name: "job-done", hash: "#/jobs/j_done", themes },
  { name: "job-failed", hash: "#/jobs/j_failed", themes },
  { name: "job-retried", hash: "#/jobs/j_retried", themes },
  { name: "job-cancelled", hash: "#/jobs/j_cancelled", themes },
  { name: "job-long-output", hash: "#/jobs/j_long_output", themes },
  // A job no runner has taken yet: its empty state, without a figure.
  { name: "job-empty", hash: "#/jobs/j_fresh", themes },
  // Pipelines and Agents show the factory as Settings does, without its
  // topics, until their own screens land. Evals says what an eval is.
  { name: "pipelines", hash: "#/pipelines", themes },
  { name: "evals", hash: "#/evals", themes },
  { name: "automations", hash: "#/automations", themes },
  // Run starts one run with any field changed for it alone; Edit changes a
  // saved automation; New starts an empty one; Delete asks in place.
  { name: "automations-run", hash: "#/automations", click: "Run nightly-e2e", shows: "#automation-run-pipeline", themes },
  { name: "automations-edit", hash: "#/automations", click: "Edit docs-sync", shows: "#automation-edit-pipeline", themes },
  { name: "automations-new", hash: "#/automations", click: "New automation", shows: "#automation-edit-pipeline", themes },
  { name: "automations-confirm", hash: "#/automations", click: "Delete docs-sync", themes },
  { name: "new-job", hash: "#/new", themes },
  // Start job on an empty form: the error sits on the prompt, which has focus.
  { name: "new-job-invalid", hash: "#/new", click: "Start job", themes },
  { name: "runners", hash: "#/runners", themes },
  // Runs wait and no runner answers: the warning leads the screen.
  { name: "stalled-runners", hash: "#/runners", scenario: "runners-stalled", themes },
  { name: "settings-overview", hash: "#/settings/overview", themes },
  { name: "settings-projects", hash: "#/settings/projects", themes },
  { name: "settings-github", hash: "#/settings/github", themes },
  { name: "settings-linear", hash: "#/settings/linear", themes },
  // GitHub and Linear set up wrong: each problem says what is wrong and
  // links its fix.
  { name: "misconfigured-settings-github", hash: "#/settings/github", scenario: "integrations-misconfigured", themes },
  { name: "misconfigured-settings-linear", hash: "#/settings/linear", scenario: "integrations-misconfigured", themes },
  { name: "settings-tokens", hash: "#/settings/tokens", themes },
  // Revoking a token asked in place, under its row, with what stops.
  { name: "settings-tokens-confirm", hash: "#/settings/tokens", click: "Revoke build-02", themes },
  // A regenerated token's one-time secret, leading the page.
  { name: "settings-tokens-secret", hash: "#/settings/tokens", click: ["Regenerate build-02", "Regenerate token"], shows: "[data-token-secret]", themes },
  { name: "settings-team", hash: "#/settings/team", themes },
  // A role change asked in place, under its member's row.
  { name: "settings-team-confirm", hash: "#/settings/team", select: ["Role for jchen", "Admin"], themes },
  { name: "settings-pipelines", hash: "#/settings/pipelines", themes },
  // A default pipeline, one that extends another on a different harness, inputs,
  // on-merge, a trigger, agent variants, an unused agent and out-of-date files.
  { name: "settings-pipelines-detail", hash: "#/settings/pipelines", scenario: "pipelines-detail", themes },
  // A step opens in a dialog from its node, which stays selected behind it.
  { name: "settings-pipelines-gate", hash: "#/settings/pipelines", scenario: "pipelines-detail", click: "Inspect step 4, approve-migration (Gate)", shows: "[data-step-inspector]", themes },
  { name: "settings-pipelines-agent-step", hash: "#/settings/pipelines", click: "Inspect step 3, implement (Agent)", shows: "[data-step-inspector]", themes },
  // An agent row opened: the variants that share its prompt.
  { name: "settings-pipelines-agent", hash: "#/settings/pipelines", scenario: "pipelines-detail", open: '[data-agent-group="implement"] summary', themes },
  { name: "settings-account", hash: "#/settings/account", themes },
  { name: "viewer-home", hash: "#/home", scenario: "viewer", themes },
  { name: "viewer-jobs", hash: "#/jobs", scenario: "viewer", themes },
  { name: "viewer-job-gate", hash: "#/jobs/j_gate", scenario: "viewer", themes },
  { name: "viewer-settings", hash: "#/settings/account", scenario: "viewer", themes },
  { name: "empty-home", hash: "#/home", scenario: "empty", themes },
  // A set-up install before its first job: the dashboard's own empty state.
  { name: "no-jobs-insights", hash: "#/insights", scenario: "no-jobs", figure: true, themes },
  { name: "empty-jobs", hash: "#/jobs", scenario: "empty", figure: true, themes },
  { name: "empty-jobs-list", hash: "#/jobs", scenario: "empty", storage: listView, figure: true, themes },
  { name: "empty-automations", hash: "#/automations", scenario: "empty", figure: true, themes },
  { name: "empty-runners", hash: "#/runners", scenario: "empty", figure: true, themes },
  { name: "empty-new-job", hash: "#/new", scenario: "empty", figure: true, themes },
  { name: "empty-settings-overview", hash: "#/settings/overview", scenario: "empty", themes },
  { name: "empty-settings-team", hash: "#/settings/team", scenario: "empty", themes },
  { name: "empty-settings-tokens", hash: "#/settings/tokens", scenario: "no-tokens", themes },
  { name: "empty-settings-projects", hash: "#/settings/projects", scenario: "empty", figure: true, themes },
  { name: "empty-settings-github", hash: "#/settings/github", scenario: "empty", themes },
  { name: "empty-settings-linear", hash: "#/settings/linear", scenario: "empty", themes },
  { name: "empty-settings-pipelines", hash: "#/settings/pipelines", scenario: "no-factory", themes },
  { name: "error-home", hash: "#/home", scenario: "error" },
  { name: "error-insights", hash: "#/insights", scenario: "error", themes },
  { name: "error-jobs", hash: "#/jobs", scenario: "error", themes },
  // A job that fails to load has no title to show, only the error.
  { name: "error-job", hash: "#/jobs/j_gate", scenario: "error", failedJob: true, themes },
  { name: "error-automations", hash: "#/automations", scenario: "error", themes },
  { name: "error-runners", hash: "#/runners", scenario: "error", themes },
  { name: "error-new-job", hash: "#/new", scenario: "error", themes },
  { name: "error-settings-overview", hash: "#/settings/overview", scenario: "setup-error", themes },
  { name: "error-settings-projects", hash: "#/settings/projects", scenario: "setup-error", themes },
  { name: "error-settings-team", hash: "#/settings/team", scenario: "error", themes },
  { name: "error-settings-tokens", hash: "#/settings/tokens", scenario: "error", themes },
  { name: "error-settings-account", hash: "#/settings/account", scenario: "error", themes },
  { name: "error-settings-github", hash: "#/settings/github", scenario: "integrations-error", themes },
  { name: "error-settings-linear", hash: "#/settings/linear", scenario: "integrations-error", themes },
  { name: "error-settings-pipelines", hash: "#/settings/pipelines", scenario: "error", themes },
  { name: "sign-in", hash: "#/jobs", scenario: "signed-out", signedOut: true, figure: true, themes },
  { name: "sign-in-invite", hash: "#/invite#minv_fixture", scenario: "signed-out-invite", signedOut: true, figure: true, themes },
  // Every way in turned off: the sign-in screen's empty state.
  { name: "empty-sign-in", hash: "#/sign-in", scenario: "signed-out-closed", signedOut: true, figure: true, themes },
  { name: "error-sign-in", hash: "#/sign-in?error=not_invited", scenario: "signed-out", signedOut: true, figure: true, themes },
  // The primitives gallery, then its dialog open, then a control under
  // keyboard focus with its tooltip.
  { name: "gallery", hash: "#/gallery", standalone: true, themes },
  { name: "gallery-dialog", hash: "#/gallery", standalone: true, themes, click: "Remove runner" },
  { name: "gallery-focus", hash: "#/gallery", standalone: true, themes, focus: "Pipeline settings" },
];

for (const theme of themes) {
  for (const [viewport, size] of Object.entries(viewports)) {
    test.describe(`${theme} ${viewport}`, () => {
      test.use({ viewport: size, colorScheme: theme });

      for (const screen of screens.filter(screen => (screen.themes || ["dark"]).includes(theme))) {
        test(screen.name, async ({ page }) => {
          await open(page, screen.hash, screen);
          if (screen.tab) await page.getByRole("tab", { name: screen.tab }).click();
          for (const name of [screen.click || []].flat()) await page.getByRole("button", { name }).click();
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
            await expect(figures, screen.figure ? "one figure" : "no figure on a screen with data").toHaveCount(screen.figure ? 1 : 0);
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
          await expect(page).toHaveScreenshot(`${screen.name}-${viewport}-${theme}.png`, { fullPage: true });
        });
      }
    });
  }
}

// horizontalOverflow lists elements that stick out past the right edge of the
// viewport, which would make a phone scroll sideways, or past the panel the
// page scrolls in on a desk.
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
