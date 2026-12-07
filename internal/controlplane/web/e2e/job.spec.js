// Job detail in a browser, against the fixtures: the gate leads the page and
// takes the keyboard in order with a visible ring, cancelling asks in place
// and Escape backs out, a failed attempt opens on its last lines, and a
// pipeline node opens its step from the keyboard.
import { expect, test } from "@playwright/test";
import { open, viewports } from "./app.js";

const ring = locator => locator.evaluate(element => getComputedStyle(element).outlineStyle);

for (const [viewport, size] of Object.entries(viewports)) {
  test.describe(viewport, () => {
    test.use({ viewport: size });

    test("the gate comes first, and Tab walks its controls in order, each with a focus ring", async ({ page }) => {
      await open(page, "#/jobs/j_gate");
      const gate = page.locator("[data-gate]");
      const facts = page.locator("[data-job-facts]");
      expect((await gate.boundingBox()).y, "the gate sits above the facts").toBeLessThan((await facts.boundingBox()).y);
      await expect(gate.getByRole("heading", { name: "Gate" })).toBeVisible();

      const order = [
        page.locator('[data-job-page] > a[href="#/jobs"]'),
        page.getByRole("button", { name: "Copy job ID j_gate" }),
        page.getByRole("button", { name: "Cancel job" }),
        // The details scroll, so the keyboard can reach them to scroll them.
        gate.locator("[data-gate-details]"),
        gate.getByRole("textbox", { name: "Reason" }),
        gate.getByRole("button", { name: "Approve" }),
        gate.getByRole("button", { name: "Deny" }),
      ];
      await order[0].focus();
      for (const [index, control] of order.entries()) {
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

    test("a failed attempt opens its failing step at the end of its log", async ({ page }) => {
      await open(page, "#/jobs/j_long_output");
      const failing = page.locator('li[data-step][data-state="failed"]');
      await expect(failing.getByRole("button").first()).toHaveAttribute("aria-expanded", "true");
      const log = failing.locator("[data-log]");
      await expect(log).toBeVisible();
      // The mono face can arrive after the first paint and re-wrap the lines;
      // the log re-pins itself to its end when it does.
      await expect.poll(() => log.evaluate(element => element.scrollHeight - element.scrollTop - element.clientHeight), { message: "the log shows its last lines" }).toBeLessThan(2);
      expect(await log.evaluate(element => getComputedStyle(element).fontFamily)).toMatch(/IBM Plex Mono/);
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

    test("a pipeline node opens its step from the keyboard", async ({ page }) => {
      await open(page, "#/jobs/j_long_output");
      const checkout = page.locator('li[data-step="checkout"]');
      await expect(checkout.locator("[data-log]")).toHaveCount(0);
      await expect(page.locator('[data-pipeline] li[data-state="skipped"] [data-pipeline-node]').first(), "a skipped step has nothing to open").toBeDisabled();
      const node = page.locator('[data-pipeline] li[data-state="succeeded"] [data-pipeline-node]').first();
      await node.focus();
      expect(await ring(node)).toBe("solid");
      await page.keyboard.press("Enter");
      await expect(checkout.locator("[data-log]")).toBeVisible();
      await expect(checkout.getByRole("button").first()).toHaveAttribute("aria-expanded", "true");
    });
  });
}
