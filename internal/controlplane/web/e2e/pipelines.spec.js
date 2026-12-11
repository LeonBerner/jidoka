// The Factory's pipelines by keyboard alone: Tab reaches a pipeline in the
// list and Enter opens its page; there Tab reaches a step, Enter opens its
// dialog, Tab stays inside the dialog, and Escape gives focus back to the step.
import { expect, test } from "@playwright/test";
import { open, viewports } from "./app.js";

test.use({ viewport: viewports.desktop });

async function focusTo(page, target, limit = 80) {
  for (let presses = 1; presses <= limit; presses++) {
    await page.keyboard.press("Tab");
    if (await target.evaluate(element => element === document.activeElement)) return presses;
  }
  throw new Error("never reached by Tab");
}

const focusInside = dialog => dialog.evaluate(element => element.contains(document.activeElement));

test("a pipeline in the list opens its page from the keyboard", async ({ page }) => {
  await open(page, "#/pipelines");
  const link = page.locator('[data-pipeline-row="web"] a');
  await focusTo(page, link);
  expect(await link.evaluate(element => getComputedStyle(element).outlineStyle), "the focused link shows its ring").toBe("solid");
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(/#\/pipelines\/web$/);
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("web");
});

test("a step opens from the keyboard, the dialog holds focus, and Escape gives focus back to the step", async ({ page }) => {
  await open(page, "#/pipelines/default");
  await focusTo(page, page.getByRole("button", { name: "Inspect step 2, implement (Agent)" }));
  // Radix hides the page behind a dialog from the accessibility tree, so the step is found by its markup from here.
  const step = page.locator('[data-step="implement"] button');
  expect(await step.evaluate(element => getComputedStyle(element).outlineStyle), "the focused step shows its ring").toBe("solid");
  await page.keyboard.press("Enter");

  const dialog = page.getByRole("dialog", { name: "Step 2, implement" });
  await expect(dialog).toBeVisible();
  await expect(step).toHaveAttribute("aria-expanded", "true");
  await expect(step, "the step stays selected behind the dialog").toHaveAttribute("data-selected", "true");
  expect(await focusInside(dialog), "focus moved into the dialog").toBe(true);

  for (let presses = 0; presses < 8; presses++) {
    await page.keyboard.press("Tab");
    expect(await focusInside(dialog), `Tab ${presses + 1} stays in the dialog`).toBe(true);
  }
  for (let presses = 0; presses < 8; presses++) {
    await page.keyboard.press("Shift+Tab");
    expect(await focusInside(dialog), `Shift+Tab ${presses + 1} stays in the dialog`).toBe(true);
  }

  await page.keyboard.press("Escape");
  await expect(dialog).toHaveCount(0);
  await expect(step).toBeFocused();
  await expect(step).not.toHaveAttribute("data-selected", "true");
});

test("Close in the dialog also returns focus to the step", async ({ page }) => {
  await open(page, "#/pipelines/web");
  await focusTo(page, page.getByRole("button", { name: "Inspect step 2, install (Shell)" }));
  const step = page.locator('[data-step="install"] button');
  await page.keyboard.press("Enter");
  const dialog = page.getByRole("dialog", { name: "Step 2, install" });
  await dialog.getByRole("button", { name: "Close" }).click();
  await expect(dialog).toHaveCount(0);
  await expect(step).toBeFocused();
});
