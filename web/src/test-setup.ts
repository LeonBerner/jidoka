import { notifyManager } from "@tanstack/react-query";
import { afterEach } from "vitest";
import { resetDocument } from "./test-dom";

// React's act() warns unless the environment says it wraps the updates a test makes.
globalThis.IS_REACT_ACT_ENVIRONMENT = true;

// TanStack Query tells a component about a change on the next timer tick, which
// act() does not wait for. So a click would return before the page re-rendered.
// A microtask is what act() does wait for.
notifyManager.setScheduler(queueMicrotask);

afterEach(async () => {
  await resetDocument();
});
