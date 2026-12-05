import assert from "node:assert/strict";
import test from "node:test";
import { contract } from "./test-fixtures.js";
import { testVite } from "./test-vite.js";

const { JobState, UserRole, job } = await contract();
const { filterCommands, jobResultLimit, paletteCommands } = await (await testVite()).ssrLoadModule("/src/palette.ts");

const gate = { kind: "gate", job: job({ id: "t_gate", title: "Backfill the region column", repository: "acme/api", state: JobState.WAITING, gate: { step: "approve-migration" } }) };
const failed = { kind: "failed", job: job({ id: "t_failed", title: "Backport the fix", repository: "acme/api", state: JobState.FAILED }) };
const jobs = [
  job({ id: "t_a1", title: "Add cursor pagination", repository: "acme/api" }),
  job({ id: "t_b2", title: "Paginate the runners table", repository: "acme/web" }),
];
const labels = commands => commands.map(command => command.label);

test("with no search the palette lists gates, actions, every page and each Settings page the role may see, but no jobs", () => {
  const commands = filterCommands(paletteCommands({ role: UserRole.ADMIN, inbox: [gate, failed], jobs, apple: true }), "");
  assert.deepEqual(labels(commands), [
    "Approve “Backfill the region column”",
    "Start a new job",
    "Inbox", "Dashboard", "Jobs", "Automations", "Runners",
    "Overview", "Projects", "GitHub", "Linear", "Tokens", "Team", "Pipelines and agents", "My Account",
  ]);
  assert.deepEqual(commands.find(command => command.id === "new-job").keys, ["N"], "the N shortcut shows beside its command");
  assert.equal(commands[0].approve, "t_gate");
  assert.equal(commands[0].detail, "approve-migration in acme/api");
  assert.equal(commands.find(command => command.label === "Overview").href, "#/settings/overview");
});

test("a viewer is offered no new job, and only the Settings pages a viewer has", () => {
  const commands = filterCommands(paletteCommands({ role: UserRole.VIEWER, inbox: [], jobs }), "");
  assert.equal(commands.some(command => command.id === "new-job"), false);
  assert.deepEqual(labels(commands.filter(command => command.group === "Settings")), ["Pipelines and agents", "My Account"]);
});

test("jobs are found by title, ID or repository", () => {
  const commands = paletteCommands({ role: UserRole.ADMIN, jobs });
  assert.deepEqual(labels(filterCommands(commands, "cursor")), ["Add cursor pagination"]);
  assert.deepEqual(labels(filterCommands(commands, "t_b2")), ["Paginate the runners table"]);
  assert.deepEqual(labels(filterCommands(commands, "acme/web")), ["Paginate the runners table"]);
  assert.deepEqual(labels(filterCommands(commands, "API cursor")), ["Add cursor pagination"], "every word must match, in any case");
});

test("a match at the start of a name comes first in its group", () => {
  assert.deepEqual(labels(filterCommands(paletteCommands({ role: UserRole.ADMIN, jobs }), "pagina")), ["Paginate the runners table", "Add cursor pagination"]);
});

test("a search lists at most a few jobs", () => {
  const many = Array.from({ length: 20 }, (_, index) => job({ id: `t_${index}`, title: `Fix bug ${index}`, repository: "acme/api" }));
  assert.equal(filterCommands(paletteCommands({ role: UserRole.ADMIN, jobs: many }), "fix").length, jobResultLimit);
});

test("a job ID the palette has not loaded still opens", () => {
  const results = filterCommands(paletteCommands({ role: UserRole.ADMIN, jobs }), " t_zz9 ");
  assert.deepEqual(results.map(command => [command.label, command.href]), [["Open job t_zz9", "#/jobs/t_zz9"]]);
  assert.equal(filterCommands(paletteCommands({ role: UserRole.ADMIN, jobs }), "t_a1").length, 1, "a loaded job is not offered twice");
});

test("a gate is found by its job's title, step or ID", () => {
  const commands = paletteCommands({ role: UserRole.ADMIN, inbox: [gate] });
  for (const query of ["approve", "region", "migration", "t_gate"]) assert.equal(filterCommands(commands, query)[0].approve, "t_gate", query);
});
