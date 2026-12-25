import { expect, test } from "vitest";
import { sentence } from "./sentence";

test("sentence capitalises a server message and ends it with a stop", () => {
  expect(sentence("github rate limit exceeded")).toBe("Github rate limit exceeded.");
  expect(sentence("Already done.")).toBe("Already done.");
});
