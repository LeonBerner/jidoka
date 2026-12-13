// The Evals page (#288): the eval that runs, its four rows comparing the live
// factory with the candidate over the same jobs, each job beside its replay,
// and the evals before it, polled while one runs.
import { expect, onTestFinished, test, vi } from "vitest";
import React, { act } from "react";
import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { EvalsPage } from "@/evals/evals-page";
import { comparisonRows, countedLine, succeededLine } from "@/evals/evals";
import { EvalSchema, EvalService, JobState, PipelineService, type GetEvalResponseSchema } from "./test-fixtures";
import { connectFailure, mockApi } from "./test-api";
import { eventually, found, query, queryAll, render } from "./test-dom";

type EvalInit = MessageInitShape<typeof EvalSchema>;
type Report = MessageInitShape<typeof GetEvalResponseSchema>;

const started = { seconds: 1_780_000_000n };
const running: EvalInit = {
  name: "9b20e41c7d3a5f6e",
  startedAt: started,
  startedBy: "alice",
  jobs: 3,
  ended: 2,
  live: { jobs: 2, succeeded: 1, mergeGateAllows: 1, medianRunTime: { seconds: 1150n }, spendPerJob: 2.8 },
  candidate: { jobs: 2, succeeded: 2, mergeGateAllows: 1, medianRunTime: { seconds: 1420n }, spendPerJob: 3.35 },
};
const finished: EvalInit = {
  name: "c41d9e0a5b6c7d8e",
  startedAt: started,
  startedBy: "bob",
  jobs: 4,
  ended: 4,
  live: { jobs: 4, succeeded: 3 },
  candidate: { jobs: 4, succeeded: 2 },
};
const runningReport: Report = {
  eval: running,
  rows: [
    { original: { jobId: "j_live1", state: JobState.DONE, runTime: { seconds: 1150n }, cost: 2.8 }, eval: { jobId: "j_eval1", state: JobState.PR_READY, runTime: { seconds: 1420n }, cost: 3.35 } },
    { original: { jobId: "j_live2", state: JobState.FAILED }, eval: { jobId: "j_eval2", state: JobState.DONE } },
    { original: { jobId: "j_live3", state: JobState.DONE }, eval: { jobId: "j_eval3", state: JobState.RUNNING } },
  ],
};

// serve answers the Evals page: the list, each eval by name, and no change
// in the factory directory.
function serve(evals: () => EvalInit[], reports: Record<string, () => Report>) {
  return mockApi()
    .on(EvalService.method.listEvals, () => ({ evals: evals() }))
    .on(EvalService.method.getEval, ({ eval: name }) => reports[name]?.() ?? connectFailure("not_found", `there is no eval "${name}"`))
    .on(PipelineService.method.getFactoryChanges, () => ({}));
}

const cells = (row: Element) => queryAll("th, td", row).map(cell => cell.textContent);

test("Evals opens on the eval that runs: how far it got, its four rows over the jobs whose replay ended, and each job beside its replay", async () => {
  serve(() => [running, finished], { [running.name!]: () => runningReport });
  await render(React.createElement(EvalsPage));
  await eventually(() => expect(document.querySelector("[data-eval-pairs]")).toBeTruthy());

  const shown = query("[data-eval]");
  expect(query("h2", shown).textContent).toBe("Eval 9b20e41");
  expect(query("[data-slot='status-badge']", shown).textContent).toBe("Running");
  expect(query("dl", shown).textContent).toContain("2 of 3 replayed");
  expect(queryAll("[data-eval-comparison] tbody tr").map(cells)).toStrictEqual([
    ["Jobs that succeeded", "1 of 2", "2 of 2", "+1"],
    ["Merge gate would allow", "1 of 2", "1 of 2", "Same"],
    ["Median run time", "19m 10s", "23m 40s", "+4m 30s"],
    ["Spend per job", "$2.80", "$3.35", "+$0.55"],
  ]);
  expect(queryAll("[data-eval-comparison] thead th").map(head => head.textContent)).toStrictEqual(["Measure", "Live factory", "Candidate", "Change"]);

  const pairs = queryAll("[data-eval-pair]");
  expect(pairs.map(pair => queryAll("a", pair).map(link => link.getAttribute("href"))), "each pair links to both job pages").toStrictEqual([
    ["#/jobs/j_live1", "#/jobs/j_eval1"],
    ["#/jobs/j_live2", "#/jobs/j_eval2"],
    ["#/jobs/j_live3", "#/jobs/j_eval3"],
  ]);
  expect(cells(pairs[0])).toStrictEqual(["j_live1", "Done", "j_eval1", "Pull request open", "19m 10s → 23m 40s", "$2.80 → $3.35"]);
  expect(cells(pairs[1]).slice(0, 4)).toStrictEqual(["j_live2", "Failed", "j_eval2", "Done"]);

  const past = query("[data-past-evals]");
  expect(query("h2", found(past.closest("section"))).textContent).toBe("Past evals");
  expect(queryAll("tbody tr", past).map(row => cells(row).slice(0, 4))).toStrictEqual([["c41d9e0", "Finished", "4 of 4 replayed", "3 → 2 of 4"]]);
  expect(query("tbody a", past).getAttribute("href")).toBe("#/evals/c41d9e0a5b6c7d8e");
});

test("an address opens an older eval, and the rest are other evals", async () => {
  const api = serve(() => [running, finished], {
    [running.name!]: () => runningReport,
    [finished.name!]: () => ({ eval: finished, rows: [] }),
  });
  await render(React.createElement(EvalsPage, { name: finished.name }));
  await eventually(() => expect(query("[data-eval] h2").textContent).toBe("Eval c41d9e0"));
  expect(query("[data-eval] [data-slot='status-badge']").textContent).toBe("Finished");
  expect(api.calls(EvalService.method.getEval).map(call => call.request.eval)).toStrictEqual([finished.name]);
  await eventually(() => expect(document.querySelector("[data-past-evals]")).toBeTruthy());
  expect(query("h2", found(query("[data-past-evals]").closest("section"))).textContent).toBe("Other evals");
});

test("it asks again every 10 seconds while an eval runs, and stops once none does", async () => {
  vi.useFakeTimers({ toFake: ["setInterval", "clearInterval", "setTimeout", "clearTimeout"] });
  onTestFinished(() => { vi.useRealTimers(); });
  let report = runningReport;
  let listed = [running, finished];
  const api = serve(() => listed, { [running.name!]: () => report });
  await render(React.createElement(EvalsPage));
  await eventually(() => expect(api.calls(EvalService.method.getEval)).toHaveLength(1));
  const asked = () => [api.calls(EvalService.method.listEvals).length, api.calls(EvalService.method.getEval).length];
  expect(asked()).toStrictEqual([1, 1]);

  await act(async () => { await vi.advanceTimersByTimeAsync(10_000); });
  expect(asked()).toStrictEqual([2, 2]);

  const done = { ...running, ended: 3 };
  listed = [done, finished];
  report = { ...runningReport, eval: done };
  await act(async () => { await vi.advanceTimersByTimeAsync(10_000); });
  await eventually(() => expect(query("[data-eval] [data-slot='status-badge']").textContent).toBe("Finished"));
  const settled = asked();
  await act(async () => { await vi.advanceTimersByTimeAsync(60_000); });
  expect(asked(), "a finished eval is not asked again").toStrictEqual(settled);
});

test("with no eval yet the page says what one is, and a replay that has not ended leaves the table out", async () => {
  let listed: EvalInit[] = [];
  serve(() => listed, { fresh: () => ({ eval: { name: "fresh", jobs: 2, ended: 0 }, rows: [] }) });
  await render(React.createElement(EvalsPage));
  await eventually(() => expect(query("[data-slot='empty-state'] h2").textContent).toBe("No evals yet"));

  listed = [{ name: "fresh", jobs: 2, ended: 0 }];
  await render(React.createElement(EvalsPage, { name: "fresh" }));
  await eventually(() => expect(query("[data-eval]").textContent).toContain("No replay has ended yet. The table fills in as they end."));
  expect(document.querySelector("[data-eval-comparison]")).toBeNull();
});

test("with trials, each side counts out of its own jobs and the change is in percentage points", () => {
  const trials = create(EvalSchema, {
    ...running, jobs: 6, ended: 6,
    live: { ...running.live, jobs: 2, succeeded: 1, mergeGateAllows: 1 },
    candidate: { ...running.candidate, jobs: 6, succeeded: 5, mergeGateAllows: 2 },
  });
  expect(comparisonRows(trials).slice(0, 2).map(row => [row.live, row.candidate, row.change])).toStrictEqual([
    ["1 of 2", "5 of 6", "+33 pts"],
    ["1 of 2", "2 of 6", "−17 pts"],
  ]);
  expect(succeededLine(trials)).toBe("1 of 2 → 5 of 6");
  expect(countedLine(trials)).toBe("The live factory counts each of the 2 jobs with a replay that ended, and the candidate each of those 6 replays.");
});

test("a side with no run or no cost says so, and the change is left blank", () => {
  const rows = comparisonRows(create(EvalSchema, { ...running, candidate: { jobs: 2, succeeded: 0, mergeGateAllows: 0 } }));
  expect(rows.slice(2).map(row => [row.candidate, row.change])).toStrictEqual([["None yet", ""], ["None reported", ""]]);
  expect(rows[0].change).toBe("−1");
});
