// The sign-in screen by keyboard alone: the way in comes first, every control
// shows its focus, and a token signs in from the keys.
import { expect, test } from "@playwright/test";
import { open, viewports } from "./app.js";

test.use({ viewport: viewports.desktop });

async function focusTo(page, target, limit = 10) {
  for (let presses = 1; presses <= limit; presses++) {
    await page.keyboard.press("Tab");
    if (await target.evaluate(element => element === document.activeElement)) return presses;
  }
  throw new Error("never reached by Tab");
}

const ring = locator => locator.evaluate(element => getComputedStyle(element).outlineStyle);

test("sign-in works from the keyboard: GitHub, then the token, then its button", async ({ page }) => {
  await open(page, "#/sign-in", { scenario: "signed-out" });
  const github = page.getByRole("link", { name: "Continue with GitHub" });
  const token = page.getByLabel("Token");
  const submit = page.getByRole("button", { name: "Sign in with token" });

  expect(await focusTo(page, github), "GitHub is the first stop").toBe(1);
  expect(await ring(github)).toBe("solid");
  expect(await focusTo(page, token), "then the token field").toBe(1);
  expect(await ring(token)).toBe("solid");
  await expect(submit).toBeDisabled();

  let sent = null;
  await page.route("**/api/jidoka.v1.IdentityService/SignIn", async route => {
    sent = route.request().postDataJSON();
    await route.fulfill({ status: 401, contentType: "application/json", body: JSON.stringify({ code: "unauthenticated", message: "that token is not valid" }) });
  });
  await page.keyboard.type("jdk_wrong");
  expect(await focusTo(page, submit), "then the button").toBe(1);
  expect(await ring(submit)).toBe("solid");
  await page.keyboard.press("Enter");
  await expect(page.getByRole("alert")).toContainText("That token is not valid");
  expect(sent).toEqual({ token: "jdk_wrong" });
});

test("an OAuth failure keeps the way to try again one Tab away", async ({ page }) => {
  await open(page, "#/sign-in?error=oauth_failed", { scenario: "signed-out" });
  await expect(page.getByRole("alert")).toContainText("Continue with GitHub to try again");
  const github = page.getByRole("link", { name: "Continue with GitHub" });
  expect(await focusTo(page, github)).toBe(1);
  await expect(github).toHaveAttribute("href", "/auth/github/start");
});
