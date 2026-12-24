import { expect, test } from "@playwright/test";
import { open, viewports } from "./app.js";

const ring = locator => locator.evaluate(element => getComputedStyle(element).outlineStyle);

for (const [viewport, size] of Object.entries(viewports)) {
  test.describe(viewport, () => {
    test.use({ viewport: size });

    test("Tab walks the Settings topics in order, each with a focus ring", async ({ page }) => {
      await open(page, "#/settings/projects");
      const topics = page.getByRole("navigation", { name: "Settings" }).getByRole("link");
      await expect(topics).toHaveText(["Projects", "Integrations", "Team", "Tokens", "My account"]);
      await topics.first().focus();
      expect(await ring(topics.first())).toBe("solid");
      await page.keyboard.press("Tab");
      await expect(topics.nth(1)).toBeFocused();
      expect(await ring(topics.nth(1))).toBe("solid");
      await page.keyboard.press("Enter");
      await expect(page.getByRole("heading", { level: 1 })).toHaveText("Integrations");
      await expect(topics.nth(1)).toHaveAttribute("aria-current", "page");
    });

    test("Manage on an integration opens its page from the keyboard, and a guide opens in a new tab", async ({ page }) => {
      await open(page, "#/settings/integrations");
      const manage = page.getByRole("link", { name: "Manage GitHub" });
      await manage.focus();
      expect(await ring(manage)).toBe("solid");
      await expect(page.getByRole("link", { name: "Turn on OpenTelemetry (opens in a new tab)" })).toHaveAttribute("target", "_blank");
      await page.keyboard.press("Enter");
      await expect(page).toHaveURL(/#\/settings\/integrations\/github$/);
      await expect(page.getByRole("heading", { level: 1 })).toHaveText("GitHub");
      await expect(page.getByRole("navigation", { name: "Settings" }).getByRole("link", { name: "Integrations" })).toHaveAttribute("aria-current", "page");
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
      const removed = page.waitForRequest(request => request.method() === "POST" && new URL(request.url()).pathname === "/api/jidoka.v1.SetupService/RemoveProject");
      await page.getByRole("group", { name: "Remove acme/docs?" }).getByRole("button", { name: "Remove repository" }).click();
      expect((await removed).postDataJSON()).toEqual({ repository: "acme/docs" });
    });

    test("Tab walks GitHub's fix links in reading order, each with a focus ring", async ({ page }) => {
      await open(page, "#/settings/integrations/github", { scenario: "integrations-misconfigured" });
      const region = page.locator('[data-settings-page="integrations/github"]');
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
      await open(page, "#/settings/integrations/linear", { scenario: "integrations-misconfigured" });
      const guide = page.getByRole("link", { name: /Map projects and teams/ });
      await guide.focus();
      expect(await ring(guide)).toBe("solid");
      await expect(guide).toHaveAttribute("href", /linear\/reference\/#which-repository-a-job-runs-in/);
    });

    test("a failed Linear load says what broke and offers Retry from the keyboard", async ({ page }) => {
      await open(page, "#/settings/integrations/linear", { scenario: "integrations-error" });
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
      const added = page.waitForRequest(request => request.method() === "POST" && new URL(request.url()).pathname === "/api/jidoka.v1.SetupService/AddProject");
      await field.press("Enter");
      expect((await added).postDataJSON()).toEqual({ repository: "acme/billing" });
    });

    test("a cap is set by typing it and pressing Enter, and an empty field asks for none", async ({ page }) => {
      await open(page, "#/settings/projects");
      const field = page.getByRole("textbox", { name: "Cap for acme/docs" });
      await expect(field).toHaveValue("1");
      await expect(page.getByRole("button", { name: "Save cap for acme/docs" })).toBeDisabled();
      const capSet = () => page.waitForRequest(request => request.method() === "POST" && new URL(request.url()).pathname === "/api/jidoka.v1.SetupService/UpdateProject");
      await field.fill("3");
      let saved = capSet();
      await field.press("Enter");
      expect((await saved).postDataJSON()).toEqual({ project: { repository: "acme/docs", maxRunningJobs: 3 }, updateMask: "maxRunningJobs" });
      await (await saved).response();
      await expect(page.locator('[aria-busy="true"]')).toHaveCount(0);
      await field.fill("");
      saved = capSet();
      await field.press("Enter");
      expect((await saved).postDataJSON()).toEqual({ project: { repository: "acme/docs" }, updateMask: "maxRunningJobs" });
    });

    test("a project's auto-merge is switched on from the keyboard", async ({ page }) => {
      await open(page, "#/settings/projects");
      const toggle = page.getByRole("switch", { name: "Auto-merge for acme/docs" });
      await expect(toggle).not.toBeChecked();
      await toggle.focus();
      expect(await ring(toggle)).toBe("solid");
      const saved = page.waitForRequest(request => request.method() === "POST" && new URL(request.url()).pathname === "/api/jidoka.v1.SetupService/UpdateProject");
      await page.keyboard.press("Space");
      expect((await saved).postDataJSON()).toEqual({ project: { repository: "acme/docs", autoMerge: true }, updateMask: "autoMerge" });
    });

    test("a role change asks in place, Escape puts the old role and the focus back, and Change role sends it", async ({ page }) => {
      await open(page, "#/settings/team");
      const role = page.getByRole("combobox", { name: "Role for jchen" });
      await role.focus();
      expect(await ring(role)).toBe("solid");
      await role.selectOption({ label: "Admin" });
      const question = page.getByRole("group", { name: "Change the role for jchen?" });
      await expect(question).toContainText("Jin Chen becomes an admin");
      await expect(question.getByRole("button", { name: "Keep" })).toBeFocused();
      await page.keyboard.press("Escape");
      await expect(question).toHaveCount(0);
      await expect(role).toBeFocused();
      await expect(role.locator("option:checked")).toHaveText("Member");

      await role.selectOption({ label: "Viewer" });
      const changed = page.waitForRequest(request => request.method() === "POST" && new URL(request.url()).pathname === "/api/jidoka.v1.TeamService/UpdateMember");
      await page.getByRole("group", { name: "Change the role for jchen?" }).getByRole("button", { name: "Change role" }).click();
      expect((await changed).postDataJSON()).toEqual({ id: "usr_9e1d7c4b2a08", role: "USER_ROLE_VIEWER" });
    });

    test("an invite is made from the keyboard, and its one-time link shows once", async ({ page }) => {
      await open(page, "#/settings/team");
      await page.route("**/api/jidoka.v1.TeamService/CreateInvite", route => route.fulfill({
        json: { invite: { id: "inv_new", role: "USER_ROLE_MEMBER", githubLogin: "ana" }, inviteUrl: "https://jidoka.acme.dev/#/invite#minv_fixture" },
      }));
      const field = page.getByRole("textbox", { name: "GitHub username" });
      await field.fill("ana");
      const made = page.waitForRequest(request => request.method() === "POST" && new URL(request.url()).pathname === "/api/jidoka.v1.TeamService/CreateInvite");
      await field.press("Enter");
      expect((await made).postDataJSON()).toEqual({ role: "USER_ROLE_MEMBER", githubLogin: "ana" });
      await expect(page.getByRole("textbox", { name: "Invite link" })).toHaveValue("https://jidoka.acme.dev/#/invite#minv_fixture");
      await expect(page.getByRole("heading", { name: "Invite link for @ana" })).toBeVisible();
    });

    test("signing out this browser warns first, and Escape keeps the session", async ({ page }) => {
      await open(page, "#/settings/account");
      const signOut = page.getByRole("button", { name: "Sign out Firefox 139 on macOS, this browser" });
      await signOut.focus();
      expect(await ring(signOut)).toBe("solid");
      await page.keyboard.press("Enter");
      const question = page.getByRole("group", { name: "Sign out this browser?" });
      await expect(question).toContainText("You will need to sign in again here");
      await expect(question.getByRole("button", { name: "Keep" })).toBeFocused();
      await page.keyboard.press("Escape");
      await expect(question).toHaveCount(0);
      await expect(signOut).toBeFocused();
    });

    test("revoking a token asks in place with what stops, and Escape gives focus back", async ({ page }) => {
      await open(page, "#/settings/tokens");
      const revoke = page.getByRole("button", { name: "Revoke build-02" });
      await revoke.focus();
      expect(await ring(revoke)).toBe("solid");
      await page.keyboard.press("Enter");
      const question = page.getByRole("group", { name: "Revoke build-02?" });
      await expect(question).toContainText("Its runner stops taking jobs, and the token can’t be brought back");
      await expect(question.getByRole("button", { name: "Keep" })).toBeFocused();
      await page.keyboard.press("Escape");
      await expect(question).toHaveCount(0);
      await expect(revoke).toBeFocused();
    });

    test("a token is made from the keyboard, and its secret takes the focus with a copy button beside it", async ({ page }) => {
      await open(page, "#/settings/tokens");
      const secret = `mch_7c2e${"f1x7ure0".repeat(7)}`;
      const created = { name: "mac-mini", role: "TOKEN_ROLE_RUNNER", prefix: "mch_7c2e", createdAt: "2026-06-01T12:00:00Z" };
      await page.route("**/api/jidoka.v1.TokenService/CreateToken", route => route.fulfill({ json: { secret, token: created, tokens: [created] } }));
      const newToken = page.getByRole("button", { name: "New token" });
      await newToken.focus();
      expect(await ring(newToken)).toBe("solid");
      await page.keyboard.press("Enter");
      const name = page.getByRole("textbox", { name: "Name" });
      await expect(name).toBeFocused();
      await page.keyboard.press("Escape");
      await expect(name).toHaveCount(0);
      await expect(newToken).toBeFocused();

      await page.keyboard.press("Enter");
      await name.fill("mac-mini");
      await page.keyboard.press("Tab");
      await expect(page.getByRole("combobox", { name: "Kind" })).toBeFocused();
      await page.getByRole("combobox", { name: "Kind" }).selectOption("runner");
      const made = page.waitForRequest(request => request.method() === "POST" && new URL(request.url()).pathname === "/api/jidoka.v1.TokenService/CreateToken");
      await name.press("Enter");
      expect((await made).postDataJSON()).toEqual({ name: "mac-mini", role: "TOKEN_ROLE_RUNNER" });
      const field = page.getByRole("textbox", { name: "Token for mac-mini" });
      await expect(field).toHaveValue(secret);
      await expect(field).toBeFocused();
      await page.keyboard.press("Tab");
      await expect(page.getByRole("button", { name: "Copy token" })).toBeFocused();
      await page.keyboard.press("Tab");
      await expect(page.getByRole("button", { name: "Done" })).toBeFocused();
      await page.keyboard.press("Enter");
      await expect(field).toHaveCount(0);
      await expect(newToken).toBeFocused();
    });
  });
}
