import { beforeEach, expect, test, vi } from "vitest";
import { now } from "../../e2e/fixtures.js";
import { job, JobService, JobSort } from "@/testing/fixtures";
import { type Api, serve, unary } from "@/testing/factory-scenario";
import { eventually, openApp, press, query, queryAll, setValue } from "@/testing/dom";

beforeEach(() => { vi.spyOn(Date, "now").mockReturnValue(Date.parse(now)); });

const homeLink = () => query('nav[aria-label="Primary"] a[href="#/home"]');

const decisions = (api: Api) => unary.flatMap(method => api.calls(method)).filter(call => call.http === "POST").map(call => ({ method: call.http, url: call.url, body: call.wire }));

async function palette() {
  await press(document.body, "k", { ctrlKey: true });
  const search = '[role="dialog"] input[role="combobox"]';
  await eventually(() => query(search));
  return query<HTMLInputElement>(search);
}

const activeOption = (field: HTMLInputElement) => query(`[id="${field.getAttribute("aria-activedescendant")}"]`);
const liveRegion = () => query('[role="dialog"] [role="status"][aria-live="polite"]');

test("Ctrl+K opens the palette on the search field, and the arrow keys and Enter go to a page", async () => {
  serve();
  await openApp("#/jobs");
  await eventually(() => expect(document.querySelector("h1")?.textContent).toBe("Jobs"));
  const field = await palette();
  expect(document.activeElement, "the search field has focus").toBe(field);
  expect(field.getAttribute("aria-controls")).toBe("palette-results");
  expect(activeOption(field).getAttribute("aria-selected")).toBe("true");
  expect(activeOption(field).textContent, "the gate waiting on me comes first").toMatch(/^Backfill the customer region column/);

  await setValue(field, "runners");
  await eventually(() => expect(liveRegion().textContent).toBe("1 result"));
  expect(activeOption(field).textContent).toBe("Runners");
  await press(field, "Enter");
  await eventually(() => expect(window.location.hash).toBe("#/runners"));
  expect(document.querySelector('[role="dialog"]'), "running a command closes the palette").toBe(null);
});

test("the palette lists shortcuts beside their commands and moves with the arrow keys", async () => {
  serve();
  await openApp("#/insights");
  await eventually(() => homeLink());
  const field = await palette();
  const options = queryAll('[role="option"]');
  const newJob = options.find(option => option.textContent?.startsWith("Start a new job"));
  if (!newJob) throw new Error("no option starts a new job");
  expect(query(".sr-only", newJob).textContent, "a screen reader hears the shortcut").toBe(", shortcut N");

  const first = field.getAttribute("aria-activedescendant");
  await press(field, "ArrowDown");
  expect(field.getAttribute("aria-activedescendant")).toBe(options[1].id);
  await press(field, "ArrowUp");
  await press(field, "ArrowUp");
  expect(field.getAttribute("aria-activedescendant"), "up from the first wraps to the last").toBe(options.at(-1)?.id);
  await press(field, "ArrowDown");
  expect(field.getAttribute("aria-activedescendant")).toBe(first);

  await setValue(field, "no such thing");
  await eventually(() => expect(liveRegion().textContent).toBe("No results for no such thing"));
  expect(field.getAttribute("aria-expanded")).toBe("false");
});

test("the palette finds a job by title, ID or repository and opens it", async () => {
  const api = serve();
  await openApp("#/insights");
  await eventually(() => homeLink());
  const field = await palette();
  await eventually(() => expect(api.calls(JobService.method.listJobs).some(call => !call.request.states.length && call.request.sort === JobSort.UPDATED && call.request.limit === 100)).toBeTruthy());
  for (const search of ["invoice rounding", "j_failed", "release"]) {
    await setValue(field, search);
    await eventually(() => expect(queryAll('[role="option"]').some(option => option.textContent?.startsWith("Backport the invoice rounding fix")), search).toBeTruthy());
  }
  await setValue(field, "j_failed");
  await eventually(() => expect(activeOption(field).textContent).toMatch(/Backport the invoice rounding fix/));
  await press(field, "Enter");
  await eventually(() => expect(window.location.hash).toBe("#/jobs/j_failed"));
});

test("Enter on a gate in the palette opens its job at the gate panel and decides nothing", async () => {
  const api = serve();
  await openApp("#/insights");
  await eventually(() => expect(homeLink().getAttribute("aria-label")).toBe("Home, 2 waiting on you"));
  const field = await palette();
  await setValue(field, "approve");
  await eventually(() => expect(activeOption(field).textContent).toMatch(/^Backfill the customer region column.*Gate approve-migration in acme\/api$/));
  await press(field, "Enter");

  await eventually(() => expect(window.location.hash).toBe("#/jobs/j_gate"));
  expect(document.querySelector('[role="dialog"]'), "going to the gate closes the palette").toBe(null);
  await eventually(() => query("[data-gate]"));
  expect(decisions(api), "only the gate panel decides").toStrictEqual([]);
  expect(homeLink().getAttribute("aria-label")).toBe("Home, 2 waiting on you");
});

test("a viewer's palette has no gates and no new job", async () => {
  serve("viewer");
  await openApp("#/jobs");
  await eventually(() => homeLink());
  await palette();
  const labels = queryAll('[role="option"]').map(option => option.textContent ?? "");
  expect(document.getElementById("palette-group-waiting-on-you")).toBe(null);
  expect(labels.some(label => label.startsWith("Start a new job"))).toBe(false);
  expect(labels.includes("My account")).toBeTruthy();
});
