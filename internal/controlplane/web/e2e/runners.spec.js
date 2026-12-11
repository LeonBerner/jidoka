// The Runners screen by keyboard alone: Remove is reached in reading order,
// shows its focus, asks in place, and Escape puts everything back.
import { expect, test } from "@playwright/test";
import { open, viewports } from "./app.js";

test.use({ viewport: viewports.desktop });

async function focusTo(page, target, limit = 60) {
  for (let presses = 1; presses <= limit; presses++) {
    await page.keyboard.press("Tab");
    if (await target.evaluate(element => element === document.activeElement)) return presses;
  }
  throw new Error("never reached by Tab");
}

test("a runner that stopped answering is removed from the keyboard, and Escape keeps it", async ({ page }) => {
  await open(page, "#/runners");
  const remove = page.getByRole("button", { name: "Remove ci-runner-old" });
  const firstJob = page.getByRole("list", { name: "Slots on mac-studio" }).getByRole("link").first();

  await focusTo(page, remove);
  expect(await remove.evaluate(element => getComputedStyle(element).outlineStyle), "the focused control shows its ring").toBe("solid");
  await page.keyboard.press("Enter");
  const confirm = page.getByRole("group", { name: "Remove ci-runner-old?" });
  await expect(confirm.getByRole("button", { name: "Keep" })).toBeFocused();
  await page.keyboard.press("Escape");
  await expect(confirm).toHaveCount(0);
  await expect(remove).toBeFocused();

  // The job on the runner below comes next in the reading order, and opens.
  await focusTo(page, firstJob, 5);
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(/#\/jobs\/j_running$/);
});

test("queued runs with no runner online lead the screen with a warning", async ({ page }) => {
  await open(page, "#/runners", { scenario: "runners-stalled" });
  const warning = page.getByRole("status").filter({ hasText: "No runner is online, so waiting runs cannot start" });
  await expect(warning).toBeVisible();
  await expect(warning).toContainText("3 runs are waiting for a runner, the oldest for 11m 50s.");
  const [warningTop, listTop] = await Promise.all([warning.boundingBox(), page.getByRole("list", { name: "Runners" }).boundingBox()]);
  expect(warningTop.y).toBeLessThan(listTop.y);
});
