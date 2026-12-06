// What every test file gets, from setupFiles in vite.config.ts: the page, the
// address, the storage and the Settings cache a test left behind are gone before
// the next test starts. Only per-test teardown belongs here.
import { afterEach } from "vitest";
import { clearSettingsCache } from "@/settings/use-resource";
import { resetDocument } from "./test-dom";

// React's act() warns unless the environment says it wraps the updates a test makes.
globalThis.IS_REACT_ACT_ENVIRONMENT = true;

afterEach(async () => {
  await resetDocument();
  clearSettingsCache();
});
