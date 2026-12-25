import { expect, test } from "vitest";
import { runner } from "@/testing/fixtures";
import { onlineHarnessSet } from "./runners";

test("the harnesses on offer are those of the runners online", () => {
  expect([...onlineHarnessSet([
      runner({ name: "online", online: true, harnesses: ["steps", "claude", "codex"] }),
      runner({ name: "offline", harnesses: ["steps", "agy"] }),
    ])]).toStrictEqual(["claude", "codex"]);
});
