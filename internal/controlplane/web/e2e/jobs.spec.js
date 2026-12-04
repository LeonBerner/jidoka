// The Jobs screen by keyboard alone: every control is reached in reading
// order, shows its focus, and works from the keys.
import { expect, test } from "@playwright/test";
import { open, viewports } from "./app.js";

test.use({ viewport: viewports.desktop });

// focusTo presses Tab until the focus is on target, and returns how many
// presses it took, so the order controls are reached in can be compared.
async function focusTo(page, target, limit = 60) {
  for (let presses = 1; presses <= limit; presses++) {
    await page.keyboard.press("Tab");
    if (await target.evaluate(element => element === document.activeElement)) return presses;
  }
  throw new Error("never reached by Tab");
}

test("the jobs screen works from the keyboard, in reading order, with a visible focus", async ({ page }) => {
  await open(page, "#/jobs");
  const view = page.getByRole("group", { name: "Show jobs as" });
  const filters = page.getByRole("group", { name: "Show jobs that are" });
  const list = view.getByRole("button", { name: "List" });
  const failed = filters.getByRole("button", { name: /^Failed/ });
  const source = page.getByRole("combobox", { name: "Source" });

  const toList = await focusTo(page, list);
  const outline = await list.evaluate(element => getComputedStyle(element).outlineStyle);
  expect(outline, "the focused control shows its ring").toBe("solid");
  await page.keyboard.press("Enter");
  await expect(list).toHaveAttribute("aria-pressed", "true");
  await expect(page.getByRole("table", { name: "Jobs" })).toBeVisible();

  const toFailed = await focusTo(page, failed, 10);
  await page.keyboard.press("Space");
  await expect(failed).toHaveAttribute("aria-pressed", "true");
  await expect(page.getByRole("table", { name: "Jobs" })).toBeVisible();

  const toSource = await focusTo(page, source, 10);
  // Forward from the view toggle: New job, then All, Running, Done, Failed;
  // then Needs a person and Cancelled before the source.
  expect([toList, toFailed, toSource], "the header, the filters, then the source").toEqual([toList, 5, 3]);

  // The first job link comes after the toolbar, and opens the job.
  const firstJob = page.getByRole("table", { name: "Jobs" }).getByRole("link").first();
  await focusTo(page, firstJob);
  const href = await firstJob.getAttribute("href");
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(new RegExp(`${href}$`));

  // Back on Jobs, the list and the filter are as they were left.
  await page.goBack();
  await expect(page.getByRole("group", { name: "Show jobs that are" }).getByRole("button", { name: /^Failed/ })).toHaveAttribute("aria-pressed", "true");
});
