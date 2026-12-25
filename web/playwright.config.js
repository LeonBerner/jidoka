import { defineConfig } from "@playwright/test";

const port = 4173;

export default defineConfig({
  testDir: "e2e",
  outputDir: "e2e/results",
  snapshotPathTemplate: "{testDir}/screenshots/{arg}{ext}",
  fullyParallel: true,
  forbidOnly: Boolean(process.env.CI),
  reporter: [["list"], ["html", { outputFolder: "e2e/report", open: "never" }], ["./e2e/changed-screens.js"]],
  // threshold is pixelmatch's per-pixel colour distance. 0.01 lets through a
  // shift of a level or two, the anti-aliasing noise between Arm and x86
  // Chromium, and fails on a token moved by a few, as in #292b33 to #2e3039.
  expect: { toHaveScreenshot: { animations: "disabled", caret: "hide", scale: "css", threshold: 0.01, maxDiffPixels: 0 } },
  use: {
    baseURL: `http://127.0.0.1:${port}`,
    colorScheme: "dark",
    reducedMotion: "reduce",
    locale: "en-US",
    timezoneId: "UTC",
    browserName: "chromium",
  },
  webServer: {
    command: "node e2e/server.js",
    env: { PORT: String(port) },
    url: `http://127.0.0.1:${port}/`,
    reuseExistingServer: false,
  },
});
