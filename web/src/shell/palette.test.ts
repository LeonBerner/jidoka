import { expect, test } from "vitest";
import { job, JobState, UserRole } from "@/testing/fixtures";
import type { InboxItem } from "@/shared/inbox";
import { filterCommands, jobResultLimit, paletteCommands, type PaletteCommand } from "./palette";

const gate: InboxItem = { kind: "gate", since: undefined, job: job({ id: "j_gate", title: "Backfill the region column", repository: "acme/api", state: JobState.WAITING, gate: { step: "approve-migration" } }) };
const failed: InboxItem = { kind: "failed", since: undefined, job: job({ id: "j_failed", title: "Backport the fix", repository: "acme/api", state: JobState.FAILED }) };
const jobs = [
  job({ id: "j_a1", title: "Add cursor pagination", repository: "acme/api" }),
  job({ id: "j_b2", title: "Paginate the runners table", repository: "acme/web" }),
];
const labels = (commands: PaletteCommand[]) => commands.map(command => command.label);

test("with no search the palette lists gates, actions, every page and each Settings page the role may see, but no jobs", () => {
  const commands = filterCommands(paletteCommands({ role: UserRole.ADMIN, inbox: [gate, failed], jobs, apple: true }), "");
  expect(labels(commands)).toStrictEqual([
    "Backfill the region column",
    "Start a new job",
    "Home", "Jobs", "Pipelines", "Agents", "Automations", "Evals", "Runners", "Insights",
    "Projects", "Integrations", "Team", "Tokens", "My account", "GitHub", "Linear",
  ]);
  expect(commands.find(command => command.id === "new-job")?.keys, "the N shortcut shows beside its command").toStrictEqual(["N"]);
  expect(commands[0]?.href, "a gate opens its job's page, where the gate is decided").toBe("#/jobs/j_gate");
  expect(commands[0]?.detail).toBe("Gate approve-migration in acme/api");
  expect(commands.find(command => command.label === "GitHub")?.href, "the pages under Integrations are found by name").toBe("#/settings/integrations/github");
});

test("a viewer is offered no new job, and only the Settings pages a viewer has", () => {
  const commands = filterCommands(paletteCommands({ role: UserRole.VIEWER, inbox: [], jobs }), "");
  expect(commands.some(command => command.id === "new-job")).toBe(false);
  expect(labels(commands.filter(command => command.group === "Settings"))).toStrictEqual(["My account"]);
});

test("jobs are found by title, ID or repository", () => {
  const commands = paletteCommands({ role: UserRole.ADMIN, jobs });
  expect(labels(filterCommands(commands, "cursor"))).toStrictEqual(["Add cursor pagination"]);
  expect(labels(filterCommands(commands, "j_b2"))).toStrictEqual(["Paginate the runners table"]);
  expect(labels(filterCommands(commands, "acme/web"))).toStrictEqual(["Paginate the runners table"]);
  expect(labels(filterCommands(commands, "API cursor")), "every word must match, in any case").toStrictEqual(["Add cursor pagination"]);
});

test("a match at the start of a name comes first in its group", () => {
  expect(labels(filterCommands(paletteCommands({ role: UserRole.ADMIN, jobs }), "pagina"))).toStrictEqual(["Paginate the runners table", "Add cursor pagination"]);
});

test("a search lists at most a few jobs", () => {
  const many = Array.from({ length: 20 }, (_, index) => job({ id: `j_${index}`, title: `Fix bug ${index}`, repository: "acme/api" }));
  expect(filterCommands(paletteCommands({ role: UserRole.ADMIN, jobs: many }), "fix").length).toBe(jobResultLimit);
});

test("a job ID the palette has not loaded still opens", () => {
  const results = filterCommands(paletteCommands({ role: UserRole.ADMIN, jobs }), " j_zz9 ");
  expect(results.map(command => [command.label, command.href])).toStrictEqual([["Open job j_zz9", "#/jobs/j_zz9"]]);
  expect(filterCommands(paletteCommands({ role: UserRole.ADMIN, jobs }), "j_a1").length, "a loaded job is not offered twice").toBe(1);
});

test("a gate is found by its job's title, step or ID", () => {
  const commands = paletteCommands({ role: UserRole.ADMIN, inbox: [gate] });
  for (const query of ["approve", "deny", "region", "migration", "j_gate"]) expect(filterCommands(commands, query)[0].id, query).toBe("gate:j_gate");
});
