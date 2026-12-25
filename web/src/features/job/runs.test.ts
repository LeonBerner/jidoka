import { expect, test } from "vitest";
import { firstChoice, focusStep, pickStep, pickTab, resumableSteps, runEnding, runLabel, runsColumn, selectionOf, type Choice } from "./runs";
import { runViews } from "@/shared/step-log";
import { GateDecision, job, JobState, pipelineStep, run, RunState, step, StepKind, StepState } from "@/testing/fixtures";

const head = "abc1234def5678901234567890abcdef12345678";
const failedAtTest = run({ id: "run_1", state: RunState.FAILED, failedStep: "test", hasCheckpoint: true, steps: [step({ name: "checkout" }), step({ name: "implement" }), step({ name: "test", state: StepState.FAILED }), step({ name: "publish", state: StepState.SKIPPED })] });
const resumed = run({ id: "run_2", state: RunState.SUCCEEDED, resumeFromStep: "test", steps: [step({ name: "checkout" }), step({ name: "implement", state: StepState.SKIPPED, resumed: true }), step({ name: "test" }), step({ name: "publish" })] });
const mergeGate = run({ id: "run_3", state: RunState.RUNNING, headSha: head });
const threeRuns = runViews([failedAtTest, resumed, mergeGate], { run_3: [] }, { job: job({ state: JobState.RUNNING }), planned: ["checkout", "implement", "test", "publish", "merge-gate", "merge"].map(name => pipelineStep({ name })) });

test("a job with three runs lists all three, newest first, the latest open and the others one line", () => {
  const selection = selectionOf(firstChoice, threeRuns);
  expect(runsColumn(threeRuns, selection).map(({ view, open }) => [runLabel(view), open])).toStrictEqual([["Merge gate run", true], ["Run 2", false], ["Run 1", false]]);

  const older = selectionOf(pickStep(firstChoice, threeRuns, "run_1"), threeRuns);
  expect(runsColumn(threeRuns, older).map(({ view, open }) => [view.number, open]), "a run picked from its line opens too").toStrictEqual([[3, true], [2, false], [1, true]]);
});

test("the step panel shows the step to look at first, until a person picks one", () => {
  expect(selectionOf(firstChoice, []), "a job with no run has nothing to show").toBe(null);
  const failed = runViews([failedAtTest], {}, { job: job({ state: JobState.FAILED }) });
  expect(selectionOf(firstChoice, failed), "the step that stopped the run").toStrictEqual({ runId: "run_1", step: "test", tab: "log" });
  expect(selectionOf(firstChoice, runViews([resumed])), "the last step that ran").toStrictEqual({ runId: "run_2", step: "publish", tab: "log" });

  const waiting = runViews([run({ id: "run_1", state: RunState.WAITING, steps: [step({ name: "checkout" }), step({ name: "approve", kind: StepKind.GATE, state: StepState.WAITING }), step({ name: "deploy", state: StepState.SKIPPED })] })], {}, { job: job({ state: JobState.WAITING }) });
  expect(focusStep(waiting[0]), "the gate that waits on a person").toBe("approve");

  const picked = pickTab(pickStep(firstChoice, failed, "run_1", "implement"), "changes");
  expect(selectionOf(picked, failed)).toStrictEqual({ runId: "run_1", step: "implement", tab: "changes" });
  expect(selectionOf(pickStep(firstChoice, failed, "run_1", "gone"), failed)?.step, "a step the run no longer has falls back to the one to look at first").toBe("test");
  expect(pickStep(firstChoice, failed, "run_9", "test"), "a run the job does not have picks nothing").toBe(firstChoice);
});

test("a step picked before a newer run started is let go, and the tab stays", () => {
  const before = runViews([failedAtTest], {}, { job: job({ state: JobState.FAILED }) });
  const choice: Choice = pickTab(pickStep(firstChoice, before, "run_1", "checkout"), "changes");
  const after = runViews([failedAtTest, run({ id: "run_2", state: RunState.RUNNING })], { run_2: [] }, { job: job({ state: JobState.RUNNING }), planned: [pipelineStep({ name: "checkout" }), pipelineStep({ name: "implement" })] });
  expect(selectionOf(choice, before)).toStrictEqual({ runId: "run_1", step: "checkout", tab: "changes" });
  expect(selectionOf(choice, after)).toStrictEqual({ runId: "run_2", step: "checkout", tab: "changes" });
});

test("a run that is not open says how it ended, naming the step", () => {
  const approvedGate = run({ id: "run_1", state: RunState.WAITING, steps: [step({ name: "approve", kind: StepKind.GATE, state: StepState.WAITING })] });
  const views = runViews([
    approvedGate,
    run({ id: "run_2", state: RunState.FAILED, resumeFromStep: "deploy", failedStep: "deploy" }),
    run({ id: "run_3", state: RunState.INTERRUPTED }),
    run({ id: "run_4", state: RunState.CANCELLED }),
    run({ id: "run_5", state: RunState.SUCCEEDED }),
  ], {}, { job: job({ state: JobState.DONE, gate: { decision: GateDecision.APPROVED } }) });
  expect(views.map(runEnding)).toStrictEqual([
    { words: "Approved at", step: "approve" },
    { words: "Failed at", step: "deploy" },
    { words: "Its runner went away" },
    { words: "Cancelled" },
    { words: "Succeeded" },
  ]);
  expect(runEnding(runViews([run({ id: "run_1", state: RunState.FAILED })])[0]), "a run that failed before any step").toStrictEqual({ words: "Failed" });
});

test("a failed job runs again from a step after checkout, up to the one that failed, in the workspace it saved", () => {
  const planned = ["checkout", "implement", "test", "publish"].map(name => pipelineStep({ name }));
  expect(resumableSteps("failed", failedAtTest, planned)).toStrictEqual(["implement", "test"]);
  expect(resumableSteps("failed", { ...failedAtTest, failedStep: "" }, []), "with no step named, the first that failed, in the run's order").toStrictEqual(["implement", "test"]);
  expect(resumableSteps("failed", { ...failedAtTest, failedStep: "checkout" }, planned), "a run that failed at checkout saved nothing to carry on in").toStrictEqual([]);
  expect(resumableSteps("failed", { ...failedAtTest, hasCheckpoint: false }, planned), "nor did one with no checkpoint").toStrictEqual([]);
  expect(resumableSteps("done", failedAtTest, planned), "a job that did not fail runs again from the start").toStrictEqual([]);
  expect(resumableSteps("failed", { ...failedAtTest, failedStep: "test" }, ["implement", "test"].map(name => pipelineStep({ name }))), "a pipeline with no checkout never carries on from its first step").toStrictEqual(["test"]);
});
