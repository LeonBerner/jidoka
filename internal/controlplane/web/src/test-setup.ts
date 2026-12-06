// What every test file gets, from setupFiles in vite.config.ts: the page, the
// address, the storage and the cache a test left behind are gone before the
// next test starts. Only per-test teardown belongs here.
import { notifyManager } from "@tanstack/react-query";
import { afterEach } from "vitest";
import { resetDocument } from "./test-dom";

// React's act() warns unless the environment says it wraps the updates a test makes.
globalThis.IS_REACT_ACT_ENVIRONMENT = true;

// TanStack Query tells a component about a change on the next timer tick, which
// act() does not wait for, so a click would return before the page had
// re-rendered. A microtask is what act() does wait for.
notifyManager.setScheduler(queueMicrotask);

afterEach(async () => {
  await resetDocument();
});
