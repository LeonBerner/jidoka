// Shared setup for the browser tests: viewports, themes, and opening a screen
// against a fixture scenario.
import { expect } from "@playwright/test";
import { isStream, loadScenario, now, respond } from "./fixtures.js";

export const viewports = {
  desktop: { width: 1440, height: 900 },
  phone: { width: 390, height: 844 },
};

// The themes the app follows from prefers-color-scheme. A screen is shot in
// dark only until its redesign moves it onto the tokens; then it lists both.
export const themes = ["dark", "light"];

// shell is what the app loads before it shows a page.
const shell = new Set(["/api/jidoka.v1.IdentityService/GetAuthStatus", "/api/jidoka.v1.IdentityService/GetMe", "/api/jidoka.v1.SetupService/GetSetup"]);

const scenarios = new Map();
function scenario(name) {
  if (!scenarios.has(name)) scenarios.set(name, loadScenario(name));
  return scenarios.get(name);
}

// open loads hash under a fixture scenario, with the clock held at the
// fixtures' now, and waits until no skeleton or busy region is left.
// held, when given, is a promise: answers past sign-in wait for it, so the test
// can see the page's loading state.
export async function open(page, hash, { scenario: name = "factory", storage = {}, held } = {}) {
  const fixtures = scenario(name);
  await page.clock.setFixedTime(new Date(now));
  await page.route(url => !["127.0.0.1", "localhost"].includes(url.hostname), route => route.abort("blockedbyclient"));
  await page.route("**/api/**", async route => {
    const request = route.request();
    // The page waits on a stream that never answers, and no message comes through it.
    if (isStream(new URL(request.url()).pathname)) return;
    if (held && !shell.has(new URL(request.url()).pathname)) await held;
    const { status, body } = respond(fixtures, request.method(), request.url(), request.postData() ?? undefined);
    await route.fulfill({ status, contentType: "application/json", body: JSON.stringify(body) });
  });
  if (Object.keys(storage).length) {
    await page.addInitScript(entries => {
      for (const [key, value] of Object.entries(entries)) window.localStorage.setItem(key, value);
    }, storage);
  }
  await page.goto(`/${hash}`);
  if (!held) await settled(page);
}

export async function settled(page) {
  await expect(page.locator("#root > *")).not.toHaveCount(0);
  // A busy button is a state the page shows, not a load still running.
  await expect(page.locator('[aria-busy="true"]:not(button)')).toHaveCount(0);
  // A face starts loading only once laid-out text needs it, and fonts.ready
  // resolves at once while nothing is loading. Lay the page out first, so a
  // screenshot never catches the fallback font.
  await page.evaluate(() => {
    document.body.getBoundingClientRect();
    return document.fonts.ready;
  });
}
