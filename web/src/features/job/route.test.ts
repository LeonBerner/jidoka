import { expect, test } from "vitest";
import React from "react";
import { JobView } from "./page";
import { mockApi } from "@/testing/api";
import { click, eventually, query, queryAll, render, selectTab } from "@/testing/dom";
import { JobState, RunService, RunState, StepState, getJob, job, pipelineStep, processOutput, run, runEvents, step, stepStarted, type Friendly, type RunRouteSchema } from "@/testing/fixtures";

const now = new Date().toISOString();
const implement = { name: "implement", harness: "claude" };

async function showJob(route?: Friendly<typeof RunRouteSchema>) {
  mockApi().on(RunService.method.listRunEvents, () => runEvents({ events: [stepStarted("implement", now), processOutput("▸ Edit src/toast.tsx\n"), stepStarted("publish", now), processOutput("Opened #12\n")] }));
  const detail = getJob({
    job: job({ id: "j_1", title: "Fix the toasts", repository: "owner/repo", state: JobState.DONE, createdAt: now, updatedAt: now }),
    steps: [pipelineStep({ name: "implement", agents: [implement] }), pipelineStep({ name: "publish" })],
    runs: [run({ id: "run_1", state: RunState.SUCCEEDED, startedAt: now, endedAt: now, route, steps: [
      step({ name: "implement", state: StepState.SUCCEEDED, duration: 62000, agents: [implement] }),
      step({ name: "publish", state: StepState.SUCCEEDED, duration: 2000 }),
    ] })],
  });
  await render(React.createElement(JobView, { detail }));
  await eventually(() => query("[data-step-panel] [data-log]"));
}

const routeTab = () => queryAll("[data-step-panel] [role='tab']").find(tab => tab.textContent === "Route");
const stepRow = (name: string) => query(`[data-runs] li[data-step="${name}"] > button`);

const route = {
  playbook: "bug-fix",
  playbookTitle: "Bug fix",
  reason: "The toast closed early because its timer ignored its duration.",
  principles: [{ name: "show-the-check-fails", title: "Show the check fails" }, { name: "fix-root-causes", title: "Fix root causes" }],
  checks: ["npm test -- toast", "npm run lint"],
};

test("an agent step shows the route its run's agent left, as the run's", async () => {
  await showJob(route);
  await click(stepRow("implement"));
  expect(routeTab()?.hasAttribute("disabled")).toBe(false);
  await selectTab("Route");
  const shown = query("[data-route]");
  expect(shown.textContent).toMatch(/^Run 1 left this route in route\.json: the playbook its agent followed, the principles that changed a decision and the checks it ran\. It is the run’s, so each of its agent steps shows it\./);
  expect(queryAll("[data-route] dt").map(term => term.textContent)).toStrictEqual(["Playbook", "Principles", "Checks"]);
  expect(queryAll("[data-route] dd").map(value => value.textContent)).toStrictEqual([
    "Bug fixThe toast closed early because its timer ignored its duration.",
    "Show the check failsFix root causes",
    "npm test -- toastnpm run lint",
  ]);
});

test("a step no agent ran, and a run that left no route, have the Route tab turned off and show the log", async () => {
  await showJob(route);
  await click(stepRow("implement"));
  await selectTab("Route");
  await click(stepRow("publish"));
  expect(routeTab()?.hasAttribute("disabled"), "the route is the agent's, so a step it did not run has none").toBe(true);
  expect(query("[data-step-panel] [data-log]").textContent).toBe("Opened #12\n");
  await click(stepRow("implement"));
  expect(query("[data-route]"), "the route comes back on the agent step").toBeTruthy();
});

test("a run with no route has the Route tab turned off on its agent step", async () => {
  await showJob();
  await click(stepRow("implement"));
  expect(routeTab()?.hasAttribute("disabled")).toBe(true);
  expect(document.querySelector("[data-route]")).toBeNull();
});

test("a route.json that is not valid says why", async () => {
  await showJob({ invalid: "route.json has an unknown playbook \"bugfix\"" });
  await click(stepRow("implement"));
  await selectTab("Route");
  expect(query("[data-route] [data-slot='problem']").textContent).toBe("route.json is not valid, so this run cannot say which playbook its agent followed: route.json has an unknown playbook \"bugfix\"");
  expect(document.querySelector("[data-route] dl"), "an invalid route names no playbook").toBeNull();
});
