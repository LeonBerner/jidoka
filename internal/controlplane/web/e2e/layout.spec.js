// Layout promises a screenshot shows but does not name, asserted on the
// rendered page so a refactor that keeps them passes and a regression fails.
import { expect, test } from "@playwright/test";
import { open, settled, viewports } from "./app.js";

// The nav's pages, in order, with the address each opens and the last step of
// the trail to it. Settings opens its first page.
const nav = [
  ["Home", "#/home", "Home"],
  ["Jobs", "#/jobs", "Jobs"],
  ["Pipelines", "#/pipelines", "Pipelines"],
  ["Agents", "#/agents", "Agents"],
  ["Automations", "#/automations", "Automations"],
  ["Evals", "#/evals", "Evals"],
  ["Runners", "#/runners", "Runners"],
  ["Insights", "#/insights", "Insights"],
  ["Settings", "#/settings/projects", "Projects"],
];

const box = locator => locator.evaluateAll(elements => elements.map(element => {
  const { top, right, bottom, left, width, height } = element.getBoundingClientRect();
  return { top, right, bottom, left, width, height };
}));

test.describe("phone", () => {
  test.use({ viewport: viewports.phone });

  test("the navigation is a bar of the five pages along the bottom, clear of the page", async ({ page }) => {
    await open(page, "#/jobs");
    const nav = page.getByRole("navigation", { name: "Primary" });
    await expect(nav.getByRole("link")).toHaveText([/^Home/, "Jobs", "Pipelines", "Runners", "Insights"]);
    await expect(page.getByRole("banner").getByRole("link", { name: /^Settings/ }), "Settings moves to the top bar").toBeVisible();
    const [bar] = await box(nav);
    expect(bar.bottom).toBe(viewports.phone.height);
    const links = await box(nav.getByRole("link"));
    expect(new Set(links.map(link => link.top)).size, "the five links share one row").toBe(1);

    await page.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight));
    const [last] = await box(page.locator(".app-main [data-page] > *").last());
    expect(last.bottom, "the end of the page scrolls above the bar").toBeLessThanOrEqual(bar.top);
  });

  test("each page of the bottom bar opens and is marked current, and Home counts what waits", async ({ page }) => {
    await open(page, "#/jobs");
    const bar = page.getByRole("navigation", { name: "Primary" });
    await expect(bar.getByRole("link", { name: "Home, 3 waiting on you" })).toBeVisible();
    for (const [label, hash] of nav.filter(([label]) => ["Home", "Jobs", "Pipelines", "Runners", "Insights"].includes(label))) {
      await bar.getByRole("link", { name: new RegExp(`^${label}`) }).click();
      await expect(page).toHaveURL(new RegExp(`${hash}$`));
      await expect(page.locator(".app-main h1"), label).toHaveCount(1);
      await expect(bar.locator('[aria-current="page"]'), label).toHaveText(new RegExp(`^${label}`));
    }
  });

  test("New job keeps Start job in view above the bar, past a long prompt", async ({ page }) => {
    await open(page, "#/new");
    const start = page.getByRole("button", { name: "Start job" });
    const [bar] = await box(page.getByRole("navigation", { name: "Primary" }));
    await expect(start, "Start job shows before any scrolling").toBeInViewport();
    await page.locator("#new-job-prompt").fill(Array.from({ length: 40 }, (_, line) => `Line ${line + 1} of the spec`).join("\n"));
    await page.locator("#new-job-prompt").focus();
    await expect(start).toBeInViewport();
    const [button] = await box(start);
    expect(button.bottom, "Start job sits above the bottom bar").toBeLessThanOrEqual(bar.top);
  });

  test("the runs chart leaves room for its last date", async ({ page }) => {
    await open(page, "#/insights");
    const chart = page.locator("[data-chart-dates]").first();
    const [frame] = await box(chart);
    const labels = await chart.locator("span span").evaluateAll(spans => spans.filter(span => span.textContent).map(span => {
      const range = document.createRange();
      range.selectNodeContents(span);
      return range.getBoundingClientRect().right;
    }));
    expect(labels.at(-1), "the last date's text ends inside the chart").toBeLessThanOrEqual(frame.right);
  });

  test("the harness and model table keeps the model, its success rate and its cost, and fits the screen", async ({ page }) => {
    await open(page, "#/insights");
    const table = page.locator('[aria-labelledby="models-table"] [data-slot=table]');
    await expect(table.locator("thead th:visible")).toHaveText(["Model", "Success rate", "Cost per run"]);
    expect(await table.evaluate(element => element.scrollWidth - element.clientWidth), "no sideways scroll").toBe(0);
  });

  test("a run's step rows each keep to one line, and the runs come before the step panel", async ({ page }) => {
    await open(page, "#/jobs/j_gate");
    const rows = page.locator("[data-runs] li[data-step] > button");
    await expect(rows.first()).toBeVisible();
    for (const row of await rows.all()) {
      const middles = (await box(row.locator(":scope > *:visible"))).map(child => child.top + child.height / 2);
      expect(Math.max(...middles) - Math.min(...middles), "one line").toBeLessThan(4);
    }
    const [runs] = await box(page.locator("[data-runs]"));
    const [panel] = await box(page.locator("[data-step-panel]"));
    expect(runs.bottom, "one column: the runs, then the step panel").toBeLessThanOrEqual(panel.top);
  });

  test("the pipelines keep their name and figures on a phone, and a pipeline's steps stack", async ({ page }) => {
    await open(page, "#/pipelines");
    const table = page.locator("table[data-pipelines]");
    await expect(table.locator('[data-pipeline-row="reviewed"] [data-figure]').nth(1)).toHaveText("90%");
    await expect(table.getByRole("columnheader", { name: "Steps" }), "seven steps do not fit a phone; the pipeline's page has them").toBeHidden();
    await expect(table.getByRole("columnheader", { name: "Jobs, 30 days" })).toBeHidden();
    const [frame] = await box(page.locator('[data-slot="table"]'));
    expect(frame.right, "the table fits the screen").toBeLessThanOrEqual(viewports.phone.width);

    await open(page, "#/pipelines/reviewed");
    const step = page.locator('[data-step="review"] button');
    const [name] = await box(step.locator("span.font-mono").first());
    const [does] = await box(step.locator("[data-step-does]"));
    expect(name.bottom, "what a step does sits under its name").toBeLessThanOrEqual(does.top);
    await expect(step.locator("[data-step-timeout]")).toBeHidden();
  });

  test("the jobs list runs the width of the screen, a row keeps its state, title and age, and there is no preview", async ({ page }) => {
    await open(page, "#/jobs");
    const [list] = await box(page.locator("[data-jobs-list]"));
    expect(list.width).toBe(viewports.phone.width);
    await expect(page.locator("[data-job-preview]")).toBeHidden();
    const row = page.locator('[data-job-row="j_review"]');
    await expect(row.locator("[data-job-meta]")).toBeHidden();
    await expect(row.locator(".pr-chip")).toBeHidden();
    await expect(row.locator("time")).toBeVisible();
    const [item] = await box(row);
    expect(item.height, "a row a finger can take").toBeGreaterThanOrEqual(48);
  });
});

test.describe("desktop", () => {
  test.use({ viewport: viewports.desktop });

  test("the jobs list and its preview sit side by side down to the panel's foot, and each scrolls on its own", async ({ page }) => {
    await page.setViewportSize({ width: viewports.desktop.width, height: 520 });
    await open(page, "#/jobs");
    const [list] = await box(page.locator("[data-jobs-list]"));
    const [preview] = await box(page.locator("[data-job-preview]"));
    const panel = await page.locator(".app-main").evaluate(element => element.getBoundingClientRect().top + element.clientTop + element.clientHeight);
    expect(preview.left, "the preview is to the right of the list").toBe(list.right);
    expect([preview.top, preview.bottom], "at the list's height").toEqual([list.top, list.bottom]);
    expect(list.bottom, "down to the panel's foot").toBe(panel);
    expect(await page.locator(".app-main").evaluate(element => element.scrollHeight - element.clientHeight), "the panel itself does not scroll").toBe(0);
    expect(await page.locator("[data-jobs-list]").evaluate(element => element.scrollHeight > element.clientHeight), "the list scrolls").toBe(true);
    await page.locator("[data-jobs-list]").evaluate(element => element.scrollTo(0, element.scrollHeight));
    const [after] = await box(page.locator("[data-job-preview]"));
    expect(after.top, "the preview stays while the list scrolls").toBe(preview.top);
  });

  test("a job's runs sit beside its step panel, each step one row of one height", async ({ page }) => {
    await open(page, "#/jobs/j_running");
    const [runs] = await box(page.locator("[data-runs-column]"));
    const [panel] = await box(page.locator("[data-step-panel]"));
    expect(runs.right, "the runs on the left").toBeLessThanOrEqual(panel.left);
    expect(Math.abs(runs.top - panel.top), "beside the step panel, not above it").toBeLessThan(24);
    const rows = await box(page.locator("[data-runs] li[data-step]"));
    expect(rows.length).toBeGreaterThan(1);
    expect(new Set(rows.map(row => row.height)).size).toBe(1);
  });

  test("Insights' figures line up in one row of four", async ({ page }) => {
    await open(page, "#/insights");
    const stats = await box(page.locator("[data-insights] > [data-slot=stat-grid] [data-slot=stat]"));
    expect(stats).toHaveLength(4);
    expect(new Set(stats.map(stat => stat.top)).size, "one row").toBe(1);
    expect(new Set(stats.map(stat => stat.height)).size, "one height").toBe(1);
  });

  test("the runs chart is 320px tall and runs the width of its panel, today last", async ({ page }) => {
    await open(page, "#/insights");
    const chart = page.locator('[data-chart="runs"]');
    const [plot] = await box(chart.locator('[role="group"]'));
    const [frame] = await box(chart.locator(":scope > div"));
    const [grid] = await box(chart.locator('[role="group"]').locator(".."));
    expect(grid.height, "320px tall").toBe(320);
    expect(frame.right - plot.right, "to the panel's padding").toBeCloseTo(16, 0);
    const days = await box(chart.locator("[data-day]"));
    expect(days).toHaveLength(30);
    expect(days.at(-1).right, "the last column ends at the plot's edge").toBeCloseTo(plot.right, 0);
    await expect(chart.locator("[data-day]").last()).toHaveAttribute("data-today", "true");
  });

  test("the model column's head lines up with its names", async ({ page }) => {
    await open(page, "#/insights");
    const head = page.locator("th[data-model-name]");
    await expect(head).toHaveCSS("text-align", "left");
  });

  test("a chart reads by keyboard: one tab stop, arrow keys move the reading, Escape closes it", async ({ page }) => {
    await open(page, "#/insights");
    const plot = page.locator('[data-chart="runs"] [role="group"]');
    await plot.focus();
    await expect(plot).toHaveCSS("outline-style", "solid");
    await page.keyboard.press("ArrowRight");
    await expect(plot.locator("[data-chart-reading]")).toBeVisible();
    await expect(plot.getByRole("status")).toHaveText(/^Today: /);
    await page.keyboard.press("ArrowLeft");
    await expect(plot.getByRole("status")).toHaveText(/^May 31: /);
    await page.keyboard.press("Escape");
    await expect(plot.locator("[data-chart-reading]")).toHaveCount(0);
    await page.keyboard.press("Tab");
    await expect(page.locator('[data-chart="runs"] [role="group"]'), "Tab leaves the chart").not.toBeFocused();
  });

  test("the New job form draws one chevron per select, one title hint, and keeps Start job in view", async ({ page }) => {
    await open(page, "#/new");
    const selects = page.locator(".app-main select");
    await expect(page.locator(".app-main [data-slot=select] > svg")).toHaveCount(await selects.count());
    for (const select of await selects.all()) await expect(select).toHaveCSS("background-image", "none");
    await expect(page.getByText("The first line becomes the job’s title")).toHaveCount(1);
    await expect(page.locator("#new-job-prompt")).toHaveAttribute("rows", "8");
    await expect(page.getByRole("button", { name: "Start job" })).toBeInViewport();
  });

  test("the New job form is used by keyboard alone, in reading order", async ({ page }) => {
    await open(page, "#/new");
    await page.locator("#new-job-repo").focus();
    const order = ["#new-job-base-branch", "#new-job-pipeline", "#new-job-prompt", "#new-job-harness", "#new-job-model", "#new-job-effort", "#new-job-advisor"];
    for (const id of order) {
      await page.keyboard.press("Tab");
      await expect(page.locator(id)).toBeFocused();
      await expect(page.locator(id)).toHaveCSS("outline-style", "solid");
    }
    await page.keyboard.press("Tab");
    const start = page.getByRole("button", { name: "Start job" });
    await expect(start).toBeFocused();
    await expect(start).toHaveCSS("outline-style", "solid");
    await page.keyboard.press("Enter");
    await expect(page.locator("#new-job-prompt"), "a failed start takes focus to the field to fix").toBeFocused();
    await expect(page.locator("#new-job-prompt")).toHaveAttribute("aria-invalid", "true");
    await expect(page.getByText("Say what the agent should do")).toBeVisible();
  });

  test("each page of the nav opens in the panel, marked current, under its trail", async ({ page }) => {
    await open(page, "#/");
    const sidebar = page.getByRole("navigation", { name: "Primary" });
    const trail = page.getByRole("navigation", { name: "Breadcrumb" });
    await expect(sidebar.getByRole("link", { name: "Home, 3 waiting on you" }), "Home counts what waits").toBeVisible();
    for (const [label, hash, last] of nav) {
      await sidebar.getByRole("link", { name: new RegExp(`^${label}`) }).click();
      await expect(page).toHaveURL(new RegExp(`${hash}$`));
      await expect(page.locator(".app-main h1"), label).toHaveCount(1);
      const current = sidebar.locator('[aria-current="page"]');
      await expect(current, label).toHaveText(new RegExp(`^${label}`));
      await expect(current, "the current item is a surface step and weight 500, not a hue").toHaveCSS("font-weight", "500");
      await expect(trail.locator('[aria-current="page"]'), label).toHaveText(last);
    }
    await page.goto("/#/jobs/j_gate");
    await expect(trail.getByRole("listitem")).toHaveText(["Jobs", "j_gate"]);
    await trail.getByRole("link", { name: "Jobs" }).click();
    await expect(page).toHaveURL(/#\/jobs$/);
  });

  test("the shell holds still while the page scrolls in its panel, inset from the strip and the edges", async ({ page }) => {
    await open(page, "#/jobs/j_long_output");
    const main = page.locator(".app-main");
    const [panel] = await box(main);
    const [strip] = await box(page.locator("[data-top-strip]"));
    expect(await page.evaluate(() => document.documentElement.scrollHeight), "the shell does not scroll").toBe(viewports.desktop.height);
    expect(await main.evaluate(element => element.scrollHeight > element.clientHeight), "the page scrolls in its panel").toBe(true);
    expect(panel.right, "8px from the right").toBe(viewports.desktop.width - 8);
    expect(panel.bottom, "8px from the bottom").toBe(viewports.desktop.height - 8);
    expect(panel.top, "under the top strip").toBe(strip.bottom);
    await main.evaluate(element => element.scrollTo(0, element.scrollHeight));
    await page.getByRole("navigation", { name: "Primary" }).getByRole("link", { name: "Runners" }).click();
    await expect(page.locator(".app-main h1")).toHaveText("Runners");
    expect(await main.evaluate(element => element.scrollTop), "a new page opens at its top").toBe(0);
  });

  test("[ hides the sidebar and shows it again, as its button does, but not while typing", async ({ page }) => {
    await open(page, "#/jobs");
    const sidebar = page.locator("[data-sidebar]");
    const toggle = page.locator("[data-top-strip]").getByRole("button");
    await expect(sidebar).toBeVisible();
    await expect(toggle).toHaveAccessibleName("Hide sidebar");
    await page.keyboard.press("[");
    await expect(sidebar).toBeHidden();
    await expect(toggle).toHaveAccessibleName("Show sidebar");
    await expect.poll(async () => (await box(page.locator(".app-main")))[0].left, "the panel takes the room, 8px from the left").toBe(8);
    await page.keyboard.press("[");
    await expect(sidebar).toBeVisible();

    await toggle.hover();
    await expect(page.getByRole("tooltip"), "the button names its key").toHaveText(/^Hide sidebar\s*\[$/);
    await toggle.click();
    await expect(sidebar).toBeHidden();
    await toggle.click();
    await expect(sidebar).toBeVisible();

    await page.goto("/#/new");
    await page.locator("#new-job-prompt").pressSequentially("Fix the [ key");
    await expect(page.locator("#new-job-prompt")).toHaveValue("Fix the [ key");
    await expect(sidebar, "[ in a field is typing").toBeVisible();
  });

  for (const [screen, hash] of [["Team", "#/settings/team"], ["Tokens", "#/settings/tokens"]]) test(`${screen} tables scroll inside their own frame, and never widen the page`, async ({ page }) => {
    await open(page, hash);
    const tables = page.locator(".app-main table");
    expect(await tables.count()).toBeGreaterThan(0);
    for (const table of await tables.all()) {
      await expect(table.locator("xpath=..")).toHaveAttribute("data-slot", "table");
      await expect(table.locator("xpath=..")).toHaveCSS("overflow-x", "auto");
    }
    for (const width of [320, 375, 768, 1024, 1280]) {
      await page.setViewportSize({ width, height: 900 });
      expect(await page.evaluate(() => document.documentElement.scrollWidth), `no sideways scroll at ${width}px`).toBe(width);
      expect(await page.locator(".app-main").evaluate(element => element.scrollWidth - element.clientWidth), `no sideways scroll in the panel at ${width}px`).toBe(0);
    }
  });

  test("a job's load error shows inside the page frame", async ({ page }) => {
    await open(page, "#/jobs/j_gate", { scenario: "error" });
    await expect(page.locator(".app-main [data-job-page] [role=alert]")).toBeVisible();
  });

  test("a page read top to bottom is capped at 1280px and centred; a list runs full width", async ({ page }) => {
    await page.setViewportSize({ width: 1920, height: 900 });
    for (const [hash, capped] of [["#/home", true], ["#/insights", true], ["#/pipelines", true], ["#/pipelines/default", true], ["#/agents", true], ["#/evals", true], ["#/jobs", false]]) {
      await open(page, hash);
      // The inside of the panel, within its hairline.
      const main = await page.locator(".app-main").evaluate(element => {
        const left = element.getBoundingClientRect().left + element.clientLeft;
        return { left, right: left + element.clientWidth, width: element.clientWidth };
      });
      const [root] = await box(page.locator(".app-main > *").first());
      if (!capped) {
        expect(root.width, `${hash} runs the width of the page`).toBe(main.width);
        continue;
      }
      expect(root.width, `${hash} is capped`).toBe(1280);
      expect(root.left - main.left, `${hash} is centred, not pinned to one side`).toBeCloseTo(main.right - root.right, 0);
    }
  });

  test("every CSS variable the app uses is defined", async ({ page }) => {
    await open(page, "#/insights");
    const missing = await page.evaluate(() => {
      const used = new Set();
      const visit = rules => {
        for (const rule of rules) {
          if (rule.cssRules) visit(rule.cssRules);
          for (const match of (rule.cssText || "").matchAll(/var\((--[\w-]+)\s*\)/g)) used.add(match[1]);
        }
      };
      for (const sheet of document.styleSheets) visit(sheet.cssRules);
      const root = getComputedStyle(document.documentElement);
      return [...used].filter(name => !root.getPropertyValue(name).trim());
    });
    expect(missing).toEqual([]);
  });
});

test.describe("loading", () => {
  for (const hash of ["#/insights", "#/jobs", "#/jobs/j_gate", "#/pipelines", "#/pipelines/default", "#/agents", "#/automations", "#/runners", "#/new", "#/settings/tokens", "#/settings/team", "#/settings/account"]) {
    test(`${hash} shows a still skeleton, not Loading text, while it loads`, async ({ page }) => {
      let release;
      const held = new Promise(resolve => { release = resolve; });
      await open(page, hash, { held });
      // Legacy screens draw .skeleton; screens on the tokens draw the Skeleton primitive.
      const skeleton = page.locator('.skeleton, [data-slot="skeleton"]').first();
      await expect(skeleton).toBeVisible();
      await expect(skeleton, "reduced motion stops the shimmer").toHaveCSS("animation-name", "none");
      await expect(page.locator(".page-note").filter({ hasText: /^Loading\b/ })).toHaveCount(0);
      release();
      await settled(page);
    });
  }
});

test.describe("figures", () => {
  // drawing is the figure's SVG as it stands, after moving the pointer across
  // it, so two readings differ only if the figure moved.
  async function drawing(page, figure) {
    const { x, y, width, height } = await figure.boundingBox();
    for (const [fx, fy] of [[0.2, 0.8], [0.5, 0.5], [0.8, 0.2]]) await page.mouse.move(x + width * fx, y + height * fy, { steps: 4 });
    await page.waitForTimeout(400);
    return figure.locator("svg").innerHTML();
  }

  test("a figure holds still under reduced motion, and answers the pointer without it", async ({ page }) => {
    await open(page, "#/runners", { scenario: "empty" });
    const figure = page.locator("[data-hairline]");
    await expect(figure.locator("svg")).toBeVisible();
    const still = await figure.locator("svg").innerHTML();
    expect(await drawing(page, figure), "reduced motion: the pointer moves nothing").toBe(still);

    await page.emulateMedia({ reducedMotion: "no-preference" });
    expect(await drawing(page, figure), "full motion: the figure answers the pointer").not.toBe(still);
  });

  for (const [name, scenario, chunks] of [["a screen with data", "factory", 1], ["an empty state", "empty", 2]]) {
    test(`${name} loads ${chunks === 1 ? "the main chunk alone" : "the figure's chunk too"}`, async ({ page }) => {
      const loaded = [];
      page.on("request", request => { if (/\/assets\/[^/]+\.js$/.test(request.url())) loaded.push(request.url()); });
      await open(page, "#/jobs", { scenario });
      expect(loaded).toHaveLength(chunks);
    });
  }
});
