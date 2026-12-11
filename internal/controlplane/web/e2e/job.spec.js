// Job detail in a browser, against the fixtures: the gate comes before the
// runs and takes the keyboard in order with a visible ring, cancelling asks in
// place and Escape backs out, a job with three runs shows each and the picked
// step's log and changes, and a failed run opens on its last lines.
import { expect, test } from "@playwright/test";
import { open, viewports } from "./app.js";

const ring = locator => locator.evaluate(element => getComputedStyle(element).outlineStyle);
const top = async locator => (await locator.boundingBox()).y;

for (const [viewport, size] of Object.entries(viewports)) {
  test.describe(viewport, () => {
    test.use({ viewport: size });

    test("the gate comes before the runs and the step panel, and Tab walks its controls in order, each with a focus ring", async ({ page }) => {
      await open(page, "#/jobs/j_gate");
      const gate = page.locator("[data-gate]");
      await expect(gate.getByRole("heading", { name: "Gate" })).toBeVisible();
      expect(await top(gate), "the gate sits above the step panel").toBeLessThan(await top(page.locator("[data-step-panel]")));
      if (viewport === "phone") expect(await top(gate), "and on a phone above the runs").toBeLessThan(await top(page.locator("[data-runs]")));

      const order = [
        page.getByRole("button", { name: "Copy job ID j_gate" }),
        page.getByRole("button", { name: "Cancel job" }),
        page.locator("[data-job-facts] a").first(),
      ];
      await order[0].focus();
      for (const [index, control] of order.entries()) {
        if (index) await page.keyboard.press("Tab");
        await expect(control).toBeFocused();
        expect(await ring(control)).toBe("solid");
      }
      const controls = [
        // The details scroll, so the keyboard can reach them to scroll them.
        gate.locator("[data-gate-details]"),
        gate.getByRole("textbox", { name: "Reason" }),
        gate.getByRole("button", { name: "Approve" }),
        gate.getByRole("button", { name: "Deny" }),
      ];
      await controls[0].focus();
      for (const [index, control] of controls.entries()) {
        if (index) await page.keyboard.press("Tab");
        await expect(control).toBeFocused();
        expect(await ring(control)).toBe("solid");
      }
    });

    test("Cancel job asks in place, and Escape gives focus back", async ({ page }) => {
      await open(page, "#/jobs/j_running");
      const cancel = page.getByRole("button", { name: "Cancel job" });
      await cancel.focus();
      await page.keyboard.press("Enter");
      const question = page.getByRole("group", { name: "Cancel this job?" });
      await expect(question).toContainText("Its runner stops the work");
      await expect(question.getByRole("button", { name: "Keep" })).toBeFocused();
      await page.keyboard.press("Escape");
      await expect(question).toHaveCount(0);
      await expect(cancel).toBeFocused();

      await cancel.click();
      const cancelled = page.waitForRequest(request => request.method() === "POST" && new URL(request.url()).pathname === "/api/jidoka.v1.JobService/CancelJob");
      await page.getByRole("group", { name: "Cancel this job?" }).getByRole("button", { name: "Cancel job" }).click();
      expect((await cancelled).postDataJSON()).toEqual({ jobId: "j_running" });
    });

    test("a job with three runs shows all three, and the picked step's log and its run's changes", async ({ page }) => {
      await open(page, "#/jobs/j_retried");
      const runs = page.locator("[data-runs] > li");
      await expect(runs).toHaveCount(3);
      await expect(page.locator("[data-run='3'] h2")).toHaveText("Run 3");
      await expect(page.locator('[data-run-line="2"]')).toContainText("Failed at publish");
      await expect(page.locator('[data-run-line="1"]')).toContainText("Failed at test");

      await page.locator('[data-run-line="2"]').click();
      const panel = page.locator("[data-step-panel]");
      await expect(panel, "the step that stopped the run shows").toContainText("Failed");
      await expect(panel.locator("[data-log]")).toContainText("Permission to acme/web.git denied");
      expect(await top(panel), "and comes into view").toBeLessThan(size.height);

      await page.locator("[data-run='2'] li[data-step='test'] button").click();
      await expect(panel.locator("[data-log]")).toContainText("Tests  392 passed");

      await panel.getByRole("tab", { name: "Changes" }).click();
      await expect(panel.locator("[data-patch-stat]")).toHaveText("2 files+37−3");
      await expect(panel.locator("[data-patch]")).toContainText("diff --git a/src/components/DateRangePicker.tsx");
      const download = page.waitForEvent("download");
      await panel.getByRole("button", { name: "Download the change as a patch" }).click();
      expect((await download).suggestedFilename()).toBe("jidoka-j_retried-run_retried_2.patch");
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth), "no sideways scroll").toBe(true);
    });

    test("a failed run opens on its failing step, at the end of its log", async ({ page }) => {
      await open(page, "#/jobs/j_long_output");
      await expect(page.locator('[data-runs] li[data-step][data-state="failed"] button')).toHaveAttribute("aria-current", "true");
      const log = page.locator("[data-step-panel] [data-log]");
      await expect(log).toBeVisible();
      // The mono face can arrive after the first paint and re-wrap the lines;
      // the log re-pins itself to its end when it does.
      await expect.poll(() => log.evaluate(element => element.scrollHeight - element.scrollTop - element.clientHeight), { message: "the log shows its last lines" }).toBeLessThan(2);
      expect(await log.evaluate(element => getComputedStyle(element).fontFamily)).toMatch(/Geist Mono/);
    });

    test("a step is picked from the keyboard, with a focus ring", async ({ page }) => {
      await open(page, "#/jobs/j_long_output");
      const checkout = page.locator('[data-runs] li[data-step="checkout"] button');
      await checkout.focus();
      expect(await ring(checkout)).toBe("solid");
      await page.keyboard.press("Enter");
      await expect(checkout).toHaveAttribute("aria-current", "true");
      await expect(page.locator("[data-step-panel] [data-step-heading]")).toContainText("checkout");
    });

    test("what Jidoka could not send shows with its error and when it tries again, and what has not been tried shows nothing", async ({ page }) => {
      await open(page, "#/jobs/j_undelivered");
      const panel = page.locator("[data-deliveries]");
      await expect(panel.getByRole("heading", { name: "Not delivered" })).toBeVisible();
      await expect(panel.locator("[data-delivery]"), "the delivery nobody tried yet is not listed").toHaveCount(2);
      const retrying = panel.locator('[data-delivery="message"]');
      await expect(retrying).toContainText("Comment on the issue");
      await expect(retrying).toContainText("502 Bad Gateway");
      await expect(retrying).toContainText("Retrying in 4m");
      await expect(panel.locator('[data-delivery="webhook"]')).toContainText("Gave up");
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth), "no sideways scroll").toBe(true);
    });

    test("Start one like this opens the new job form filled from the job", async ({ page }) => {
      await open(page, "#/jobs/j_retried");
      await page.getByRole("link", { name: "Start one like this" }).click();
      await expect(page).toHaveURL(/#\/new\?from=j_retried$/);
      await expect(page.locator("[data-new-job-from]")).toHaveText("Filled from j_retried");
      await expect(page.locator("#new-job-repo")).toHaveValue("acme/web");
      await expect(page.locator("#new-job-pipeline")).toHaveValue("web");
      await expect(page.locator("#new-job-prompt")).toHaveValue(/^Support keyboard navigation in the date range picker/);
    });
  });
}
