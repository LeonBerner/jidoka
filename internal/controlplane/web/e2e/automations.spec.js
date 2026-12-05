// The Automations screen by keyboard alone: Run opens a dialog that holds
// focus, Escape closes it and gives focus back to Run, an automation from a
// file shows where it lives, and Delete asks in place.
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

const focusInside = dialog => dialog.evaluate(element => element.contains(document.activeElement));

test("Run opens from the keyboard, holds focus inside, and Escape gives focus back to Run", async ({ page }) => {
  await open(page, "#/automations");
  const run = page.getByRole("button", { name: "Run nightly-e2e" });
  await focusTo(page, run);
  expect(await run.evaluate(element => getComputedStyle(element).outlineStyle), "the focused control shows its ring").toBe("solid");
  await page.keyboard.press("Enter");

  const dialog = page.getByRole("dialog", { name: "Run nightly-e2e" });
  await expect(dialog).toBeVisible();
  await expect(dialog.getByRole("textbox", { name: "Prompt" })).toBeFocused();

  // Tab goes round inside the dialog, forwards and back, and never out of it.
  for (let presses = 0; presses < 14; presses++) {
    await page.keyboard.press("Tab");
    expect(await focusInside(dialog), `Tab ${presses + 1} stays in the dialog`).toBe(true);
  }
  for (let presses = 0; presses < 14; presses++) {
    await page.keyboard.press("Shift+Tab");
    expect(await focusInside(dialog), `Shift+Tab ${presses + 1} stays in the dialog`).toBe(true);
  }

  await page.keyboard.press("Escape");
  await expect(dialog).toHaveCount(0);
  await expect(run).toBeFocused();
});

test("New automation opens on its name, and Escape returns to the button", async ({ page }) => {
  await open(page, "#/automations");
  const create = page.getByRole("button", { name: "New automation" });
  await focusTo(page, create);
  await page.keyboard.press("Enter");
  const dialog = page.getByRole("dialog", { name: "New automation" });
  await expect(dialog.getByRole("textbox", { name: "Name" })).toBeFocused();
  await page.keyboard.press("Escape");
  await expect(dialog).toHaveCount(0);
  await expect(create).toBeFocused();
});

test("an automation from a file says where it lives from the keyboard, and has no Edit or Delete", async ({ page }) => {
  await open(page, "#/automations");
  const row = page.locator('tr[data-automation="weekly-deps"]');
  await expect(row.getByRole("button", { name: "Edit weekly-deps" })).toHaveCount(0);
  await expect(row.getByRole("button", { name: "Delete weekly-deps" })).toHaveCount(0);
  const badge = row.locator('[data-source="file"]');
  await focusTo(page, badge);
  await expect(page.getByRole("tooltip")).toContainText("factory/automations/");
  await expect(page.getByRole("tooltip")).toContainText("Change it there");

  const saved = page.locator('tr[data-automation="docs-sync"]');
  await expect(saved.getByRole("button", { name: "Edit docs-sync" })).toBeVisible();
  await expect(saved.locator('[data-source="file"]')).toHaveCount(0);
});

test("schedules read in words beside their cron, and the one that cannot be said stays a cron", async ({ page }) => {
  await open(page, "#/automations");
  await expect(page.locator('tr[data-automation="docs-sync"] [data-schedule-words]')).toHaveText("Weekdays at 09:00");
  await expect(page.locator('tr[data-automation="docs-sync"] [data-schedule-cron]')).toHaveText("0 9 * * 1-5");
  await expect(page.locator('tr[data-automation="weekly-deps"] [data-schedule-words]')).toHaveText("On Monday at 09:00");
  await expect(page.locator('tr[data-automation="stale-branches"] [data-schedule-cron]')).toHaveText("15 */6 * * 1-5");
  await expect(page.locator('tr[data-automation="stale-branches"] [data-schedule-words]')).toHaveCount(0);
  await expect(page.locator('tr[data-automation="triage-sentry-errors"] [data-column="schedule"]')).toHaveText("Manual");
});

test("Delete asks in place, Escape keeps the automation, and focus goes back to Delete", async ({ page }) => {
  await open(page, "#/automations");
  const remove = page.getByRole("button", { name: "Delete docs-sync" });
  await focusTo(page, remove);
  await page.keyboard.press("Enter");
  const confirm = page.getByRole("group", { name: "Delete docs-sync?" });
  await expect(confirm.getByRole("button", { name: "Keep" })).toBeFocused();
  await page.keyboard.press("Escape");
  await expect(confirm).toHaveCount(0);
  await expect(remove).toBeFocused();
});
