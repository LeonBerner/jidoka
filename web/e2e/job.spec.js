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
        // Each file of the change has one stop for its lines, however many it has.
        ...["migrations/0042_customer_region.sql", "internal/customers/region.go", "scripts/backfill.sh"].flatMap(path => {
          const file = gate.locator(`[data-changed-file="${path}"]`);
          return [file.locator("summary"), file.locator("button[data-line]").first()];
        }),
        gate.getByRole("textbox", { name: "Reason" }),
        gate.getByRole("button", { name: "Approve" }),
        gate.getByRole("button", { name: "Deny" }),
      ];
      // Send back stays off until there is something to say.
      await expect(gate.getByRole("button", { name: "Send back" })).toBeDisabled();
      await controls[0].focus();
      for (const [index, control] of controls.entries()) {
        if (index) await page.keyboard.press("Tab");
        await expect(control).toBeFocused();
        expect(await ring(control)).toBe("solid");
      }
    });

    test("a person comments on lines of the change, and one Send back takes every comment", async ({ page }) => {
      await open(page, "#/jobs/j_gate");
      const gate = page.locator("[data-gate]");
      const file = gate.locator('[data-changed-file="internal/customers/region.go"]');
      await file.getByRole("button", { name: "Comment on line 18" }).focus();
      await page.keyboard.press("ArrowDown");
      await expect(file.getByRole("button", { name: "Comment on line 19 before the change" })).toBeFocused();
      await page.keyboard.press("Enter");
      await expect(file.getByRole("textbox")).toBeFocused();
      await page.keyboard.type("Say why an unknown country was empty.");
      await gate.locator('[data-changed-file="scripts/backfill.sh"]').getByRole("button", { name: "Comment on line 4", exact: true }).click();
      await page.keyboard.type("Read it from the environment.");
      const posted = page.waitForRequest(request => request.url().endsWith("/SendBackGate"));
      await gate.getByRole("button", { name: "Send back" }).click();
      expect((await posted).postDataJSON()).toEqual({
        jobId: "j_gate",
        runId: "run_gate_1",
        comments: [
          { commit: "7c1e0b2f9a4d6385e1c7b0a92d4f6e8135a7c9d0", path: "internal/customers/region.go", line: 19, side: "DIFF_SIDE_OLD", body: "Say why an unknown country was empty." },
          { path: "scripts/backfill.sh", line: 4, side: "DIFF_SIDE_NEW", body: "Read it from the environment." },
        ],
      });
    });

    test("a plan's gate lists every job it would start, with its repository and prompt, before Approve", async ({ page }) => {
      await open(page, "#/jobs/j_plan_gate", { scenario: "linked-work" });
      const gate = page.locator("[data-gate]");
      await expect(gate.getByRole("heading", { name: "Approving starts 4 jobs from jobs.json" })).toBeVisible();
      const planned = gate.locator("[data-planned-job]");
      await expect(planned).toHaveCount(4);
      await expect(gate.locator('[data-planned-job="1"]')).toContainText("acme/payments-api");
      await expect(gate.getByLabel("Prompt for acme/payments-api")).toContainText("Add `currency` (ISO 4217, such as EUR)");
      await expect(gate.locator('[data-planned-job="1.on_merge.1"]')).toContainText("acme/storefront");
      await expect(gate.locator('[data-planned-job="2"]')).toContainText("reference=PAY-12");
      const approve = gate.getByRole("button", { name: "Approve" });
      for (const each of await planned.all()) expect(await top(each), "each job comes before Approve").toBeLessThan(await top(approve));

      const prompt = gate.getByLabel("Prompt for acme/payments-api");
      await prompt.focus();
      await expect(prompt).toBeFocused();
      expect(await ring(prompt)).toBe("solid");
      const width = await page.evaluate(() => document.documentElement.scrollWidth);
      expect(width, "nothing in the gate runs past the page").toBeLessThanOrEqual(size.width);
    });

    test("a plan's page lists its linked jobs as one piece of work, with each pull request and its checks", async ({ page }) => {
      await open(page, "#/jobs/j_plan", { scenario: "linked-work" });
      const linked = page.locator("[data-linked]");
      await expect(linked.locator("[data-work-count]")).toHaveText("1 of 5 merged");
      const rows = linked.locator("[data-linked-job]");
      await expect(rows).toHaveCount(4);
      await expect(rows.nth(0)).toContainText("acme/payments-api");
      await expect(rows.nth(1), "a job sits after the job that started it").toContainText("acme/storefront");
      expect(await rows.nth(1).evaluate(row => parseFloat(getComputedStyle(row).paddingLeft)), "and is indented under it").toBeGreaterThan(await rows.nth(0).evaluate(row => parseFloat(getComputedStyle(row).paddingLeft)));
      await expect(rows.nth(0).getByRole("link", { name: "Pull request #418, merged" })).toHaveAttribute("href", "https://github.com/acme/payments-api/pull/418");
      await expect(rows.nth(1).locator("[data-checks]")).toHaveText("2 of 9 checks running");
      await expect(rows.nth(2).locator("[data-checks]")).toHaveText("1 of 5 checks failed");
      await expect(rows.nth(2).locator("[data-later-job]")).toContainText("Waits for the pull request in acme/admin to merge");
      await expect(rows.nth(3).locator("[data-later-job]")).toContainText("Will not start. The job before it was cancelled");
      await rows.nth(0).getByRole("link", { name: "Open job Return the currency with each price" }).focus();
      expect(await ring(rows.nth(0).getByRole("link", { name: "Open job Return the currency with each price" }))).toBe("solid");
      const width = await page.evaluate(() => document.documentElement.scrollWidth);
      expect(width, "nothing in the list runs past the page").toBeLessThanOrEqual(size.width);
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
