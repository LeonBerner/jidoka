// The inbox on Home and the command palette in a browser, against the
// fixtures: deciding a gate sends the job page's request, the palette works
// from the keyboard alone and only ever goes to a gate, and every address
// lands somewhere.
import { expect, test } from "@playwright/test";
import { open, viewports } from "./app.js";

const approval = page => page.waitForRequest(request => request.method() === "POST" && new URL(request.url()).pathname === "/api/jidoka.v1.JobService/ApproveGate");

for (const [viewport, size] of Object.entries(viewports)) {
  test.describe(viewport, () => {
    test.use({ viewport: size });

    test("a gate is approved from Home, with its reason", async ({ page }) => {
      await open(page, "#/home");
      const gate = page.locator('[data-inbox-gate="j_gate"]');
      await gate.getByRole("textbox", { name: /^Reason for/ }).fill("Checked the plan with the DBA");
      const posted = approval(page);
      await gate.getByRole("button", { name: "Approve" }).click();
      expect((await posted).postDataJSON()).toEqual({ jobId: "j_gate", reason: "Checked the plan with the DBA" });
    });

    test("a gate is denied from Home", async ({ page }) => {
      await open(page, "#/home");
      const posted = page.waitForRequest(request => request.method() === "POST" && new URL(request.url()).pathname === "/api/jidoka.v1.JobService/DenyGate");
      await page.locator('[data-inbox-gate="j_gate"]').getByRole("button", { name: "Deny" }).click();
      expect((await posted).postDataJSON()).toEqual({ jobId: "j_gate" });
    });

    test("a gate in the palette opens its job's gate panel, by keyboard alone", async ({ page }) => {
      const decisions = [];
      page.on("request", request => { if (request.method() === "POST" && /Gate$/.test(new URL(request.url()).pathname)) decisions.push(request.url()); });
      await open(page, "#/insights");
      await page.keyboard.press("Control+K");
      const field = page.getByRole("combobox", { name: "Search pages, jobs and commands" });
      await expect(field).toBeFocused();
      await page.keyboard.type("backfill");
      const option = page.getByRole("option", { selected: true });
      await expect(option).toHaveText(/^Backfill the customer region column.*Gate approve-migration/);
      await expect(page.getByRole("status").filter({ hasText: "2 results" }), "the gate, and its job").toBeAttached();
      await page.keyboard.press("Enter");
      await expect(page).toHaveURL(/#\/jobs\/j_gate$/);
      await expect(page.locator("[data-gate]")).toBeVisible();
      expect(decisions, "only the gate panel decides").toEqual([]);
    });
  });
}

test("the palette opens from its button, moves with the arrows, and Escape gives focus back", async ({ page }) => {
  await open(page, "#/jobs");
  const trigger = page.getByRole("button", { name: /^Search/ }).first();
  await trigger.focus();
  await page.keyboard.press("Enter");
  const field = page.getByRole("combobox", { name: "Search pages, jobs and commands" });
  await expect(field).toBeFocused();
  const first = await field.getAttribute("aria-activedescendant");
  await page.keyboard.press("ArrowDown");
  await expect(field).not.toHaveAttribute("aria-activedescendant", first);
  await page.keyboard.press("Escape");
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await expect(trigger).toBeFocused();
});

test("Home counts what waits on me in the nav, from any page", async ({ page }) => {
  await open(page, "#/runners");
  await expect(page.getByRole("navigation", { name: "Primary" }).getByRole("link", { name: "Home, 3 waiting on you" })).toBeVisible();
});

test("every address lands on a page, and one the app does not know lands on Home", async ({ page }) => {
  const landings = [
    ["#/", "#/", "Home"],
    ["#/setup", "#/setup", "Home"],
    ["#/settings", "#/settings/projects", "Settings"],
    ["#/settings/integrations/github", "#/settings/integrations/github", "Settings"],
    ["#/inbox", "#/inbox", "Home"],
    ["#/dashboard", "#/dashboard", "Home"],
    ["#/jobs", "#/jobs", "Jobs"],
    ["#/jobs/j_gate", "#/jobs/j_gate", "Jobs"],
    ["#/new", "#/new", "Jobs"],
    ["#/pipelines", "#/pipelines", "Pipelines"],
    ["#/agents", "#/agents", "Agents"],
    ["#/automations", "#/automations", "Automations"],
    ["#/evals", "#/evals", "Evals"],
    ["#/runners", "#/runners", "Runners"],
    ["#/insights", "#/insights", "Insights"],
  ];
  for (const [from, to, lit] of landings) {
    await open(page, from);
    await expect(page, from).toHaveURL(new RegExp(`${to.replace(/[/#]/g, "\\$&")}$`));
    await expect(page.locator(".app-main h1"), from).toHaveCount(1);
    await expect(page.getByRole("navigation", { name: "Primary" }).locator('[aria-current="page"]'), from).toHaveText(new RegExp(`^${lit}`));
  }
});
