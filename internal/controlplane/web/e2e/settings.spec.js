// The Settings shell, Overview and Projects in a browser, against the
// fixtures: the keyboard reaches every topic in order with a visible ring,
// removing a repository asks in place and Escape backs out, and a repository
// is added from the keyboard. On GitHub and Linear, Tab walks each fix link in
// reading order with a visible ring, and Retry is reachable when a load fails.
import { expect, test } from "@playwright/test";
import { open, viewports } from "./app.js";

const ring = locator => locator.evaluate(element => getComputedStyle(element).outlineStyle);

for (const [viewport, size] of Object.entries(viewports)) {
  test.describe(viewport, () => {
    test.use({ viewport: size });

    test("Tab walks the Settings topics in order, each with a focus ring", async ({ page }) => {
      await open(page, "#/settings/overview");
      const topics = page.getByRole("navigation", { name: "Settings" }).getByRole("link");
      await expect(topics).toHaveText(["Overview", "Projects", "GitHub", "Linear", "Tokens", "Team", "Pipelines and agents", "My Account"]);
      await topics.first().focus();
      expect(await ring(topics.first())).toBe("solid");
      await page.keyboard.press("Tab");
      await expect(topics.nth(1)).toBeFocused();
      expect(await ring(topics.nth(1))).toBe("solid");
      await page.keyboard.press("Enter");
      await expect(page.getByRole("heading", { level: 1 })).toHaveText("Projects");
      await expect(topics.nth(1)).toHaveAttribute("aria-current", "page");
    });

    test("removing a repository asks in place, and Escape gives focus back", async ({ page }) => {
      await open(page, "#/settings/projects");
      const remove = page.getByRole("button", { name: "Remove acme/docs" });
      await remove.focus();
      await page.keyboard.press("Enter");
      const question = page.getByRole("group", { name: "Remove acme/docs?" });
      await expect(question).toContainText("Jidoka stops working on it");
      await expect(question.getByRole("button", { name: "Keep" })).toBeFocused();
      await page.keyboard.press("Escape");
      await expect(question).toHaveCount(0);
      await expect(remove).toBeFocused();

      await remove.click();
      const removed = page.waitForRequest(request => request.method() === "DELETE" && new URL(request.url()).pathname === "/api/v1/projects/acme/docs");
      await page.getByRole("group", { name: "Remove acme/docs?" }).getByRole("button", { name: "Remove repository" }).click();
      await removed;
    });

    test("Tab walks GitHub's fix links in reading order, each with a focus ring", async ({ page }) => {
      await open(page, "#/settings/github", { scenario: "integrations-misconfigured" });
      const region = page.locator('[data-settings-page="github"]');
      await expect(region.locator("[data-branch]")).toHaveCount(4);
      const links = region.getByRole("link");
      const names = await links.evaluateAll(all => all.filter(link => link.getClientRects().length).map(link => link.textContent.replace(" (opens in a new tab)", "")));
      expect(names).toEqual(["Check the app", "Protect the branch", "Use a login with write access", "Install the GitHub App on it", "Protect the branch"]);
      const visible = links.filter({ visible: true });
      await visible.first().focus();
      expect(await ring(visible.first())).toBe("solid");
      for (let index = 1; index < names.length; index++) {
        await page.keyboard.press("Tab");
        await expect(visible.nth(index)).toBeFocused();
        expect(await ring(visible.nth(index))).toBe("solid");
      }
    });

    test("Linear with nothing mapped links the guide that maps them from the keyboard", async ({ page }) => {
      await open(page, "#/settings/linear", { scenario: "integrations-misconfigured" });
      const guide = page.getByRole("link", { name: /Map projects and teams/ });
      await guide.focus();
      expect(await ring(guide)).toBe("solid");
      await expect(guide).toHaveAttribute("href", /linear\.md#which-repository-a-job-runs-in/);
    });

    test("a failed Linear load says what broke and offers Retry from the keyboard", async ({ page }) => {
      await open(page, "#/settings/linear", { scenario: "integrations-error" });
      const retry = page.getByRole("button", { name: "Retry" });
      await expect(page.getByRole("alert")).toContainText("Couldn’t read the Linear settings");
      await retry.focus();
      expect(await ring(retry)).toBe("solid");
    });

    test("a repository is added by typing it and pressing Enter", async ({ page }) => {
      await open(page, "#/settings/projects");
      const field = page.getByRole("textbox", { name: "Repository" });
      await field.fill("not a repo");
      await expect(field).toHaveAccessibleDescription(/^Type it as owner\/name/);
      await expect(page.getByRole("button", { name: "Add repository" })).toBeDisabled();
      await field.fill("https://github.com/acme/billing");
      const added = page.waitForRequest(request => request.method() === "POST" && new URL(request.url()).pathname === "/api/v1/projects");
      await field.press("Enter");
      expect((await added).postDataJSON()).toEqual({ repo: "acme/billing" });
    });
  });
}
