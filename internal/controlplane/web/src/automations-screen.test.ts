// The Automations screen as redesigned on the design system (#26): a schedule
// said in words beside its cron, a file's automation told apart from one saved
// in Jidoka, and dialogs that trap focus, close on Escape, give focus back and
// cannot be closed mid-request.
import { expect, test } from "vitest";
import React, { act, type ComponentProps } from "react";
import { AutomationList } from "@/automations/automation-list";
import { AutomationsPage } from "@/automations/automations-page";
import { automation, AutomationService, job, JobState, pipelineSpec, PipelineService, SetupService, type Automation } from "./test-fixtures";
import { connectFailure, mockApi } from "./test-api";
import { active, buttonNamed, click, deferred, eventually, focus, markup, press, query, render, unmount, visit } from "./test-dom";

const now = Date.UTC(2026, 5, 1, 12, 0, 0);
const ago = (seconds: number) => new Date(now - seconds * 1000).toISOString();
const inHours = (hours: number) => new Date(now + hours * 3600 * 1000).toISOString();


const weekdays = automation({ name: "nightly-review", spec: { repository: "acme/web", pipeline: "default", schedule: "0 9 * * 1-5", timezone: "Europe/Oslo", prompt: "Review open pull requests." }, nextDue: inHours(2), editable: false, lastJob: { job: job({ id: "j_last", state: JobState.DONE, createdAt: ago(600), updatedAt: ago(300) }), outcome: "Reviewed 2 pull requests" } });
const unsayable = automation({ name: "odd-hours", spec: { repository: "acme/api", pipeline: "default", schedule: "*/7 * * * *", timezone: "UTC", prompt: "Sweep." }, nextDue: inHours(1), editable: true });
const manual = automation({ name: "triage", spec: { repository: "acme/api", pipeline: "default", harness: "codex", model: "gpt-5-codex", prompt: "Triage errors." }, editable: true });

function listOf(automations: Automation[], props: Partial<ComponentProps<typeof AutomationList>> = {}) {
  return markup(React.createElement(AutomationList, { automations, now, canRun: true, onRun() {}, onEdit() {}, onDelete() {}, ...props }));
}

test("a schedule reads in words first, with its cron and timezone, and the cron alone when the words would guess", () => {
  const list = listOf([weekdays, unsayable, manual]);
  const row = (name: string) => query(`tr[data-automation="${name}"]`, list);

  const said = query("[data-schedule]", row("nightly-review"));
  expect(query("[data-schedule-words]", said).textContent).toBe("Weekdays at 09:00");
  expect(query("[data-schedule-cron]", said).textContent).toBe("0 9 * * 1-5");
  expect(said.textContent).toMatch(/Europe\/Oslo/);
  expect(query("[data-next-due]", row("nightly-review")).textContent).toBe("in 2h");
  expect(query("[data-next-due]", row("nightly-review")).title, "the full time is in the title").toMatch(/\d/);

  const bare = query("[data-schedule]", row("odd-hours"));
  expect(bare.querySelector("[data-schedule-words]"), "an expression it cannot say exactly gets no sentence").toBe(null);
  expect(query("[data-schedule-cron]", bare).textContent).toBe("*/7 * * * *");

  expect(row("triage").querySelector("[data-schedule]")).toBe(null);
  expect(query('[data-column="schedule"]', row("triage")).textContent).toMatch(/^Manual$/);
  expect(query("[data-override]", row("triage")).textContent).toMatch(/Codex\s*gpt-5-codex/);
});

test("a paused automation is not due, and says whose account holds it", () => {
  const paused = automation({ name: "held", spec: { repository: "acme/api", pipeline: "default", schedule: "0 9 * * *", timezone: "UTC", prompt: "Sweep." }, editable: true, createdBy: "alice", paused: true });
  const list = listOf([paused]);
  const due = query('tr[data-automation="held"] [data-column="due"]', list);
  expect(due.querySelector("[data-next-due]")).toBe(null);
  expect(query("[data-paused]", due).textContent).toBe("Paused");
  expect(query("[data-paused]", due).title).toBe("Paused while alice cannot start jobs");
});

test("an automation from a file is badged and read only, and one saved in Jidoka can be edited and deleted", () => {
  const list = listOf([weekdays, manual]);
  const file = query('tr[data-automation="nightly-review"]', list);
  const saved = query('tr[data-automation="triage"]', list);

  expect(file.dataset.source).toBe("file");
  const badge = query('[data-slot="badge"][data-source="file"]', file);
  expect(badge.textContent).toMatch(/^File/);
  expect(badge.getAttribute("tabindex"), "the keyboard reaches the badge and its tooltip").toBe("0");
  expect(badge.className.includes("status"), "a source is neutral, never a state's hue").toBe(false);
  expect(file.querySelector('button[aria-label="Run nightly-review"]'), "a file's automation can still run").toBeTruthy();
  expect(file.querySelector('[aria-label="Edit nightly-review"]')).toBe(null);
  expect(file.querySelector('[aria-label="Delete nightly-review"]')).toBe(null);

  expect(saved.dataset.source).toBe("saved");
  expect(saved.querySelector("[data-source]")).toBe(null);
  expect(saved.querySelector('[aria-label="Edit triage"]')).toBeTruthy();
  expect(saved.querySelector('[aria-label="Delete triage"]')).toBeTruthy();

  const viewer = listOf([weekdays, manual], { canRun: false });
  expect(viewer.querySelectorAll("tr[data-automation] button").length, "a viewer starts and changes nothing").toBe(0);
});

test("the last run is a link to its job with its state as a badge", () => {
  const list = listOf([weekdays, manual]);
  const link = query<HTMLAnchorElement>('tr[data-automation="nightly-review"] a[data-last-run]', list);
  expect(link.getAttribute("href")).toBe("#/jobs/j_last");
  expect(query("[data-slot=status-badge]", link).dataset.andon).toBe("done");
  expect(query("time", link).textContent).toBe("5m ago");
  expect(query('tr[data-automation="triage"]', list).textContent).toMatch(/Never/);
});

const { updateAutomation, deleteAutomation, runAutomation } = AutomationService.method;

// serve is the control plane with the given automations on it. Deleting one
// takes it off the list; the other calls a test makes are answered by what
// it adds with on.
function serve(automations: Automation[]) {
  return mockApi()
    .on(SetupService.method.listRepositories, () => ({ repositories: ["acme/web", "acme/api"] }))
    .on(PipelineService.method.listPipelines, () => ({ pipelines: [pipelineSpec({ name: "default" })], defaultPipeline: "default" }))
    .on(AutomationService.method.listAutomations, () => ({ automations }))
    .on(deleteAutomation, ({ name }) => {
      automations = automations.filter(item => item.name !== name);
      return {};
    })
    .on(runAutomation, () => ({ job: { id: "j_started" }, created: true }))
    .on(updateAutomation, () => ({}));
}

async function showAutomations() {
  visit("#/automations");
  await render(React.createElement(AutomationsPage, { runners: [] }));
  await eventually(() => expect(document.querySelector("tr[data-automation]")).toBeTruthy());
}

const dialog = () => document.querySelector('[role="dialog"]');
const openDialog = () => query('[role="dialog"]');

test("Run opens a dialog that holds focus, closes on Escape and gives focus back to Run", async () => {
  serve([weekdays, manual]);
  await showAutomations();
  const run = query('tr[data-automation="nightly-review"] button[aria-label="Run nightly-review"]');
  await focus(run);
  await click(run);

  await eventually(() => expect(dialog()).toBeTruthy());
  await eventually(() => expect(openDialog().contains(document.activeElement), "focus moves into the dialog").toBeTruthy());
  expect(active().id, "to the prompt, which is what a run changes").toBe("automation-run-prompt");
  expect(openDialog().getAttribute("aria-modal"), "Radix hides the rest of the page instead").toBe(null);
  const labelledBy = openDialog().getAttribute("aria-labelledby");
  expect(labelledBy ? document.getElementById(labelledBy)?.textContent ?? "" : "").toMatch(/Run nightly-review/);

  await press(active(), "Escape");
  await eventually(() => expect(dialog(), "Escape closes it").toBe(null));
  await eventually(() => expect(document.activeElement === run, "focus returns to the button that opened it").toBeTruthy());
});

test("New automation opens on its name, and Escape returns focus to the button", async () => {
  serve([manual]);
  await showAutomations();
  const create = buttonNamed("New automation");
  await focus(create);
  await click(create);
  await eventually(() => expect(document.activeElement?.id).toBe("automation-edit-name"));
  await press(active(), "Escape");
  await eventually(() => expect(dialog()).toBe(null));
  await eventually(() => expect(document.activeElement === create).toBeTruthy());
});

test("while a request is out the dialog cannot be closed, and it closes once the request is done", async () => {
  const held = deferred<void>();
  const api = serve([manual]).on(updateAutomation, async () => {
    await held.promise;
    return {};
  });
  await showAutomations();
  const edit = query('button[aria-label="Edit triage"]');
  await focus(edit);
  await click(edit);
  await eventually(() => expect(document.activeElement?.id).toBe("automation-edit-prompt"));
  await eventually(() => expect(document.querySelectorAll("#automation-edit-repo option").length).toBe(2));

  await click(query('button[type="submit"]', openDialog()));
  await eventually(() => expect(api.writes().map(([name]) => name)).toStrictEqual(["AutomationService/UpdateAutomation"]));
  const submit = query<HTMLButtonElement>('button[type="submit"]', openDialog());
  expect(submit.disabled).toBe(true);
  expect(submit.getAttribute("aria-busy")).toBe("true");
  expect(submit.textContent).toMatch(/Saving/);

  await press(active(), "Escape");
  await click(query('button[aria-label="Close"]', openDialog()));
  expect(dialog(), "Escape and Close do nothing while it saves").toBeTruthy();
  expect(buttonNamed("Cancel", openDialog()).disabled).toBe(true);

  await act(async () => held.resolve());
  await eventually(() => expect(dialog(), "the saved dialog closes itself").toBe(null));
  await eventually(() => expect(document.activeElement === edit).toBeTruthy());
});

test("a run that starts after the page has gone does not pull the person to its job", async () => {
  const held = deferred<void>();
  const api = serve([manual]).on(runAutomation, async () => {
    await held.promise;
    return { job: { id: "j_late" }, created: true };
  });
  await showAutomations();
  await click(query('button[aria-label="Run triage"]'));
  await eventually(() => expect(document.querySelectorAll("#automation-run-repo option").length).toBe(2));
  await click(query('button[type="submit"]', openDialog()));
  await eventually(() => expect(api.writes().map(([name]) => name)).toStrictEqual(["AutomationService/RunAutomation"]));

  window.location.hash = "#/runners";
  await unmount();
  await act(async () => held.resolve());
  await act(() => new Promise(resolve => setTimeout(resolve, 20)));
  expect(window.location.hash).toBe("#/runners");
});

test("a failed request leaves the dialog open with the reason, and it closes again", async () => {
  serve([manual]).on(updateAutomation, () => connectFailure("invalid_argument", "schedule is not a cron expression"));
  await showAutomations();
  await click(query('button[aria-label="Edit triage"]'));
  await eventually(() => expect(document.querySelectorAll("#automation-edit-repo option").length).toBe(2));
  await click(query('button[type="submit"]', openDialog()));
  await eventually(() => expect(openDialog().querySelector('[data-slot="error-banner"][role="alert"]')?.textContent || "").toMatch(/schedule is not a cron expression/));
  expect(query<HTMLButtonElement>('button[type="submit"]', openDialog()).disabled, "it can be tried again").toBe(false);
  await press(active(), "Escape");
  await eventually(() => expect(dialog()).toBe(null));
});

test("Delete asks in place with ConfirmInline, Escape keeps the automation and returns focus to Delete, confirming deletes it", async () => {
  const api = serve([weekdays, manual]);
  await showAutomations();
  const rowOrNull = () => document.querySelector('tr[data-automation="triage"]');
  const row = () => query('tr[data-automation="triage"]');
  const remove = query('button[aria-label="Delete triage"]', row());
  await focus(remove);
  await click(remove);

  const confirm = () => row().querySelector('[data-slot="confirm-inline"]');
  const asking = () => query('[data-slot="confirm-inline"]', row());
  await eventually(() => expect(confirm()).toBeTruthy());
  expect(asking().getAttribute("aria-label")).toBe("Delete triage?");
  expect(row().querySelector('button[aria-label="Run triage"]'), "it takes the place of the row's buttons").toBe(null);
  const keep = buttonNamed("Keep", asking());
  expect(document.activeElement === keep, "focus goes to the way back").toBeTruthy();
  expect(api.writes(), "nothing is deleted yet").toStrictEqual([]);

  await press(keep, "Escape");
  await eventually(() => expect(confirm()).toBe(null));
  await eventually(() => expect(document.activeElement === row().querySelector(`button[aria-label="Delete triage"]`)).toBeTruthy());
  expect(api.writes()).toStrictEqual([]);

  await click(query('button[aria-label="Delete triage"]', row()));
  await eventually(() => expect(confirm()).toBeTruthy());
  await click(buttonNamed("Delete", asking()));
  await eventually(() => expect(api.writes()).toStrictEqual([["AutomationService/DeleteAutomation", { name: "triage" }]]));
  await eventually(() => expect(rowOrNull(), "the row goes once the list reloads").toBe(null));
  expect(document.querySelector('tr[data-automation="nightly-review"]')).toBeTruthy();
});
