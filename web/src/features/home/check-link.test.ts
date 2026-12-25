import { expect, test } from "vitest";
import { checkLink } from "./check-link";

test("a setup check links to the page that holds more about it", () => {
  expect(checkLink("GitHub")).toStrictEqual(["#/settings/integrations/github", "Open GitHub settings"]);
  expect(checkLink("GitHub Issues")).toStrictEqual(["#/settings/integrations/github", "Open GitHub settings"]);
  expect(checkLink("Linear")).toStrictEqual(["#/settings/integrations/linear", "Open Linear settings"]);
  expect(checkLink("git.acme.dev"), "a Forgejo's check is named for its host, and its card is on Integrations").toStrictEqual(["#/settings/integrations", "Open Integrations"]);
  expect(checkLink("OpenTelemetry")).toStrictEqual(["#/settings/integrations", "Open Integrations"]);
  expect(checkLink("Projects")).toStrictEqual(["#/settings/projects", "Open Projects settings"]);
  expect(checkLink("Agents"), "the factory has pages of its own").toStrictEqual(["#/agents", "Open Agents"]);
  expect(checkLink("Factory"), "out-of-date factory files are a notice on Pipelines").toStrictEqual(["#/pipelines", "Open Pipelines"]);
  expect(checkLink("Runner"), "runners have a page of their own").toStrictEqual(["#/runners", "Open Runners"]);
  expect(checkLink("Unknown")).toStrictEqual(["", ""]);
});
