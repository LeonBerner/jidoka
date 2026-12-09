import { expect, test } from "vitest";
import { at, create, utf8, AgentRefSchema, GateDecision, HistoryKind, job, JobState, historyEntry, pipelineStep, processOutput, run, RunState, step, stepStarted, StepKind, StepState, runEvent, type Friendly, type StepResultSchema } from "./test-fixtures";
import { blankStep, executionDuration, gateDecisionNote, groupExecutions, latestAction, noStepsNote, outputLimit, pipeline, runSpend, runStatus, spend, stepStateName, stepTime, steps, stitchExecution, type PipelineNode } from "@/step-log";

const output = processOutput;
const started = (name: string) => stepStarted(name, "2026-11-17T21:24:57Z");
const result = (name: string, state: StepState, extra: Friendly<typeof StepResultSchema> = {}) => step({ name, state, ...extra });

test("each step keeps what it printed", () => {
  const events = [started("checkout"), output("Switched to a new branch\n", "stderr"), started("test"), output("ok  pkg\n"), output("PASS\n")];
  const results = [
    result("checkout", StepState.SUCCEEDED, { duration: 5088 }),
    result("test", StepState.FAILED, { duration: 900, error: "command exited with status 1" }),
    result("publish", StepState.SKIPPED),
  ];
  expect(steps(events, results, RunState.FAILED).map(({ name, output, state, error }) => ({ name, output, state, error }))).toStrictEqual([
    { name: "checkout", output: "Switched to a new branch\n", state: "succeeded", error: "" },
    { name: "test", output: "ok  pkg\nPASS\n", state: "failed", error: "command exited with status 1" },
    { name: "publish", output: "", state: "skipped", error: "" },
  ]);
});

test("a step's result says its time, spend and whether it resumed, in the words the page uses", () => {
  const [checkout, resumed] = steps([], [
    result("checkout", StepState.SUCCEEDED, { duration: 5088, tokens: 12000n, costUsd: 0.12, kind: StepKind.COMMAND }),
    result("plan", StepState.SKIPPED, { resumed: true }),
  ], RunState.SUCCEEDED);
  expect(checkout.durationMillis).toBe(5088);
  expect(checkout.tokens).toBe(12000);
  expect(checkout.costUsd).toBe(0.12);
  expect(checkout.kind).toBe(StepKind.COMMAND);
  expect(resumed.resumed).toBe(true);
  expect(resumed.durationMillis, "a step with no duration has none, not zero").toBe(undefined);
  expect(resumed.tokens).toBe(undefined);
});

test("a step state of the API reads as one word, in a single table", () => {
  const words = Object.fromEntries(Object.entries(StepState).flatMap(([name, value]) => typeof value === "number" ? [[name, stepStateName(value)]] : []));
  expect(words).toStrictEqual({
    UNSPECIFIED: "unknown", PENDING: "pending", RUNNING: "running", SUCCEEDED: "succeeded", FAILED: "failed", SKIPPED: "skipped",
    WAITING: "waiting", APPROVED: "approved", DENIED: "denied", TIMED_OUT: "timed_out", CANCELLED: "cancelled", HELD: "held", UNKNOWN: "unknown",
  });
  expect(Object.values(RunState).filter(value => typeof value === "number").map(runStatus)).toStrictEqual(["unknown", "queued", "running", "waiting", "succeeded", "failed", "cancelled", "timed_out", "interrupted"]);
});

test("a run from before the steps runner keeps its stage output", () => {
  const events = [runEvent({ type: "stage.started", message: "name=unit tests kind=script" }), output("ok\n"), runEvent({ type: "stage.started", message: "name=agent kind=agent" }), output("{}")];
  const results = [result("unit tests", StepState.SUCCEEDED), result("agent", StepState.SUCCEEDED)];
  expect(steps(events, results, RunState.SUCCEEDED).map(step => [step.name, step.output])).toStrictEqual([["unit tests", "ok\n"], ["agent", "{}"]]);
});

test("while a run is going its last step is the one running", () => {
  const going = steps([started("checkout"), started("plan"), output("thinking")], [], RunState.RUNNING);
  expect(going.map(step => [step.name, step.state])).toStrictEqual([["checkout", "succeeded"], ["plan", "running"]]);
  expect(steps([started("checkout"), started("plan")], [], RunState.FAILED).map(step => step.state), "a run that ended says nothing about a step it recorded no result for").toStrictEqual(["unknown", "unknown"]);
});

test("a step keeps the end of long output", () => {
  const [kept] = steps([started("test"), output("a".repeat(outputLimit)), output("the failure")], [], RunState.RUNNING);
  expect(kept.output.length).toBe(outputLimit);
  expect(kept.output.endsWith("the failure")).toBeTruthy();
});

test("200 kB of output keeps its last 64 kB and says it was trimmed", () => {
  const chunk = `${"x".repeat(1023)}\n`;
  const events = [started("test"), ...Array.from({ length: 200 }, () => output(chunk)), output("the failure\n")];
  const [long] = steps(events, [result("test", StepState.FAILED)], RunState.FAILED);
  expect(long.output.length).toBe(outputLimit);
  expect(long.output.endsWith("the failure\n")).toBeTruthy();
  expect(long.trimmed).toBe(true);
  const [short] = steps([started("test"), output("ok\n")], [result("test", StepState.SUCCEEDED)], RunState.SUCCEEDED);
  expect(short.trimmed).toBe(false);
});

test("a multibyte character split across chunks decodes whole", () => {
  const bytes = utf8("é");
  const events = [started("plan"), output(bytes.slice(0, 1)), output(bytes.slice(1))];
  expect(steps(events, [], RunState.RUNNING)[0].output).toBe("é");
});

test("the bytes of an event are its output, each stream decoded on its own", () => {
  const events = [started("plan"), output("out ", "stdout"), output("err\n", "stderr"), output("done\n", "stdout"), runEvent({ type: "process.exit", message: "ignored", data: utf8("not output") })];
  expect(steps(events, [], RunState.RUNNING)[0].output).toBe("out err\ndone\n");
  expect(steps([output("before any step\n")], [], RunState.RUNNING).length, "output before a step starts belongs to none").toBe(0);
});

test("a step starts when its first event says so", () => {
  const [plan] = steps([stepStarted("plan", "2026-11-19T15:00:00Z")], [], RunState.RUNNING);
  expect(plan.startedAt).toBe(Date.parse("2026-11-19T15:00:00Z"));
  const [untimed] = steps([runEvent({ type: "step.started", message: "name=plan" })], [], RunState.RUNNING);
  expect(untimed.startedAt, "an event with no time starts no clock").toBe(undefined);
});

test("the pipeline shows every step it plans, and the ones not reached yet", () => {
  const planned = (names: string[]) => names.map(name => pipelineStep({ name }));
  const ran = [blankStep("checkout", "succeeded"), blankStep("plan", "running")];
  expect(pipeline(planned(["checkout", "plan", "test"]), ran, "running").map(step => [step.name, step.state])).toStrictEqual([["checkout", "succeeded"], ["plan", "running"], ["test", "pending"]]);
  expect(pipeline(planned(["checkout", "plan", "test"]), [], "").map(step => step.state)).toStrictEqual(["pending", "pending", "pending"]);
  expect(pipeline(planned(["checkout", "test"]), [blankStep("checkout", "failed")], "failed").map(step => step.state)).toStrictEqual(["failed", "skipped"]);
  expect(pipeline(planned(["new"]), [blankStep("old", "succeeded")], "succeeded").map(step => step.name)).toStrictEqual(["old"]);
});

test("the latest action is the last line agent-log marked as one", () => {
  expect(latestAction("Claude Code started\n▸ Read go.mod\nThinking it over\n▸ Run go test ./...\nok\n")).toBe("Run go test ./...");
  expect(latestAction("plain output\n")).toBe("");
  expect(latestAction()).toBe("");
});

test("a running step counts up from when it started, and an ended one shows how long it took", () => {
  const start = Date.parse("2026-11-19T15:00:00Z");
  expect(stepTime({ state: "running", startedAt: start }, start + 192000)).toBe("3m 12s");
  expect(stepTime({ state: "succeeded", startedAt: start, durationMillis: 45000 }, start + 999999)).toBe("45s");
  expect(stepTime({ state: "waiting", durationMillis: 0 }, start + 999999)).toBe("");
  expect(stepTime({ state: "pending" })).toBe("");
  expect(stepTime({ state: "timed_out", kind: StepKind.GATE, durationMillis: 5000 }), "a gate that timed out has no run time").toBe("");
  expect(stepTime({ state: "timed_out", kind: StepKind.COMMAND, durationMillis: 5000 })).toBe("5s");
});

test("pipeline names each step's agents, from the run once it ran and the pipeline before", () => {
  const review = { name: "review", harness: "agy", model: "gemini-4-neon-high" };
  const implement = { name: "implement", harness: "claude" };
  const planned = [pipelineStep({ name: "checkout" }), pipelineStep({ name: "implement", agents: [implement] }), pipelineStep({ name: "review", agents: [review] })];
  const agents = (list: PipelineNode[]) => list.map(step => step.agents.map(({ name, harness, model }) => ({ name, harness, model })));
  const withModel = { ...implement, model: "opus" };
  const ran = [
    { ...blankStep("checkout", "succeeded"), agents: [] },
    { ...blankStep("implement", "succeeded"), agents: [create(AgentRefSchema, withModel)] },
  ];
  expect(agents(pipeline(planned, ran, "running"))).toStrictEqual([[], [{ ...withModel }], [{ ...review }]]);
  const recorded = steps([], [result("review", StepState.SUCCEEDED, { agents: [review] })], RunState.SUCCEEDED);
  expect(recorded[0].agents?.map(agent => agent.name)).toStrictEqual(["review"]);
  const going = steps([runEvent({ type: "stage.started", message: "name=implement kind=agent" }), runEvent({ type: "stage.started", message: "name=review kind=agent" })], [], RunState.RUNNING);
  expect(agents(pipeline(planned, going, "running")).map(list => list.map(agent => agent.name))).toStrictEqual([[], ["implement"], ["review"]]);
  // A step that ran and called no agent, such as one that skipped a branch, shows none.
  const none = steps([], [result("checkout", StepState.SUCCEEDED), result("implement", StepState.SUCCEEDED), result("review", StepState.FAILED)], RunState.FAILED);
  expect(agents(pipeline(planned, none, "failed"))).toStrictEqual([[], [], []]);
});

test("spend never shows an unreported cost as free", () => {
  expect(spend({ tokens: 394651, costUsd: 0.42 })).toBe("395k tokens · $0.42");
  expect(spend({ tokens: 524789, costUnknown: true })).toBe("525k tokens · cost not reported");
  expect(spend({ tokens: 60000, costUsd: 0.2, costUnknown: true })).toBe("60k tokens · $0.20+");
  expect(spend({ tokens: 12000n }), "the API sends tokens as a bigint").toBe("12k tokens");
  expect(spend({})).toBe("");
  const results = [step({ name: "checkout" }), step({ name: "implement", tokens: 394651n, costUsd: 0.42 }), step({ name: "review", tokens: 524789n, costUnknown: true }), step({ name: "publish", tokens: 159671n, costUsd: 0.26 })];
  expect(runSpend(results)).toBe("1.1M tokens · $0.68+");
  expect(runSpend([step({ name: "review", tokens: 10n, costUnknown: true })])).toBe("10 tokens · cost not reported");
  expect(runSpend([])).toBe("");
  const [review] = steps([], [result("review", StepState.SUCCEEDED, { tokens: 10n, costUnknown: true })], RunState.SUCCEEDED);
  expect(review.costUnknown).toBe(true);
  expect(review.tokens).toBe(10);
});

test("a run with no steps says why, and never waits forever on a finished run", () => {
  expect(noStepsNote("queued", false)).toBe("No step has started.");
  expect(noStepsNote("running", false)).toBe("Loading steps");
  expect(noStepsNote("running", true)).toBe("No step has started.");
  expect(noStepsNote("failed", false)).toBe("Loading steps");
  expect(noStepsNote("failed", true)).toBe("No steps ran.");
  expect(noStepsNote("cancelled", true)).toBe("No steps ran.");
});

const attempt = (groups: ReturnType<typeof groupExecutions>) => groups.map(g => [g.number, g.runs.map(r => r.id)]);

test("groupExecutions stitches gate-resumed runs into one attempt while keeping genuine retries separate", () => {
  // Single gate pause + continuation -> 1 execution.
  expect(attempt(groupExecutions([
      run({ id: "run_1", state: RunState.WAITING }),
      run({ id: "run_2", state: RunState.SUCCEEDED, resumeFromStep: "implement" }),
    ]))).toStrictEqual([[1, ["run_1", "run_2"]]]);

  // Multi-gate pipeline -> 1 execution across all 3 runs.
  expect(attempt(groupExecutions([
      run({ id: "run_1", state: RunState.WAITING }),
      run({ id: "run_2", state: RunState.WAITING, resumeFromStep: "implement" }),
      run({ id: "run_3", state: RunState.RUNNING, resumeFromStep: "deploy" }),
    ]))).toStrictEqual([[1, ["run_1", "run_2", "run_3"]]]);

  // Failed run + checkpoint retry -> 2 separate attempts.
  expect(attempt(groupExecutions([
      run({ id: "run_1", state: RunState.FAILED }),
      run({ id: "run_2", state: RunState.SUCCEEDED, resumeFromStep: "review" }),
    ]))).toStrictEqual([[1, ["run_1"]], [2, ["run_2"]]]);

  // Manual rerun / PR Steward requeue -> 2 separate attempts.
  expect(attempt(groupExecutions([
      run({ id: "run_1", state: RunState.SUCCEEDED }),
      run({ id: "run_2", state: RunState.RUNNING }),
    ]))).toStrictEqual([[1, ["run_1"]], [2, ["run_2"]]]);

  // Gate-resumed execution that fails, then retried from failed step -> Attempt 1 = [r1, r2], Attempt 2 = [r3].
  expect(attempt(groupExecutions([
      run({ id: "run_1", state: RunState.WAITING }),
      run({ id: "run_2", state: RunState.FAILED, resumeFromStep: "implement" }),
      run({ id: "run_3", state: RunState.SUCCEEDED, resumeFromStep: "implement" }),
    ]))).toStrictEqual([[1, ["run_1", "run_2"]], [2, ["run_3"]]]);

  // Denied gate followed by full Run again (no resumeFromStep) -> 2 separate attempts.
  expect(attempt(groupExecutions([
      run({ id: "run_1", state: RunState.WAITING }),
      run({ id: "run_2", state: RunState.RUNNING }),
    ]))).toStrictEqual([[1, ["run_1"]], [2, ["run_2"]]]);
});

const head = "abc1234def5678901234567890abcdef12345678";

test("a merge gate run is part of the attempt of the run that opened its pull request, and so is its retry", () => {
  expect(attempt(groupExecutions([
      run({ id: "run_1", state: RunState.SUCCEEDED }),
      run({ id: "run_2", state: RunState.QUEUED, headSha: head }),
    ]))).toStrictEqual([[1, ["run_1", "run_2"]]]);

  // A lost runner: the merge gate run is retried with the same head.
  expect(attempt(groupExecutions([
      run({ id: "run_1", state: RunState.SUCCEEDED }),
      run({ id: "run_2", state: RunState.INTERRUPTED, headSha: head }),
      run({ id: "run_3", state: RunState.SUCCEEDED, headSha: head }),
    ]))).toStrictEqual([[1, ["run_1", "run_2", "run_3"]]]);

  // A gate, the run that resumed after it and opened the pull request, then the merge gate run.
  expect(attempt(groupExecutions([
      run({ id: "run_1", state: RunState.WAITING }),
      run({ id: "run_2", state: RunState.SUCCEEDED, resumeFromStep: "implement" }),
      run({ id: "run_3", state: RunState.SUCCEEDED, headSha: head }),
    ]))).toStrictEqual([[1, ["run_1", "run_2", "run_3"]]]);

  // A fix run the PR Steward queued is a new attempt, and the merge gate run of its new head joins it.
  expect(attempt(groupExecutions([
      run({ id: "run_1", state: RunState.SUCCEEDED }),
      run({ id: "run_2", state: RunState.SUCCEEDED, headSha: head }),
      run({ id: "run_3", state: RunState.SUCCEEDED }),
      run({ id: "run_4", state: RunState.RUNNING, headSha: "fedcba9876543210" }),
    ]))).toStrictEqual([[1, ["run_1", "run_2"]], [2, ["run_3", "run_4"]]]);
});

// opened is the run that opened the pull request, in the shipped default
// pipeline, whose merge gate run is checkout, merge-gate and merge.
const opened = run({
  id: "run_1",
  state: RunState.SUCCEEDED,
  runner: "vm-1",
  steps: [
    result("checkout", StepState.SUCCEEDED, { duration: 4000 }),
    result("implement", StepState.SUCCEEDED, { duration: 50000 }),
    result("publish", StepState.SUCCEEDED, { duration: 3000 }),
  ],
});
const defaultPipeline = ["checkout", "implement", "publish", "merge-gate", "merge"].map(name => pipelineStep({ name }));
const restores = (list: { name: string; restore?: { runId: string; runner: string; head: string; state: string; output: string } }[]) =>
  list.filter(step => step.restore).map(({ name, restore }) => [name, restore?.runId, restore?.runner, restore?.head, restore?.state, restore?.output]);

test("a merge gate run continues its attempt after publish, with its checkout of the head tucked under publish", () => {
  const mergeGate = run({
    id: "run_2",
    state: RunState.SUCCEEDED,
    runner: "vm-2",
    headSha: head,
    steps: [
      result("checkout", StepState.SUCCEEDED, { duration: 2000 }),
      result("merge-gate", StepState.SUCCEEDED, { duration: 20000 }),
      result("merge", StepState.SUCCEEDED, { duration: 1000 }),
    ],
  });
  const eventsByRun = {
    run_1: [started("checkout"), output("Cloned origin/main\n"), started("implement"), started("publish"), output("Opened #12\n")],
    run_2: [started("checkout"), output("HEAD is now at abc1234\n"), started("merge-gate"), output("risk: low\n"), started("merge")],
  };

  const stitched = stitchExecution([opened, mergeGate], eventsByRun, { job: job({ state: JobState.DONE }), isLatest: true });
  expect(stitched.status).toBe("succeeded");
  expect(stitched.list.map(s => [s.name, s.state, s.durationMillis ?? null])).toStrictEqual([
      ["checkout", "succeeded", 4000],
      ["implement", "succeeded", 50000],
      ["publish", "succeeded", 3000],
      ["merge-gate", "succeeded", 20000],
      ["merge", "succeeded", 1000],
    ]);
  expect(stitched.list[0].output, "checkout keeps the first run's clone").toBe("Cloned origin/main\n");
  expect(stitched.list[3].output).toBe("risk: low\n");
  expect(restores(stitched.list)).toStrictEqual([["publish", "run_2", "vm-2", head, "succeeded", "HEAD is now at abc1234\n"]]);
  expect(stitched.orphanRestores).toStrictEqual([]);
  expect(pipeline(defaultPipeline, stitched.list, stitched.status).map(s => s.state)).toStrictEqual(["succeeded", "succeeded", "succeeded", "succeeded", "succeeded"]);
});

test("a retried merge gate run takes the place of the one whose runner was lost", () => {
  const lost = run({ id: "run_2", state: RunState.INTERRUPTED, runner: "vm-2", headSha: head });
  const retried = run({
    id: "run_3",
    state: RunState.FAILED,
    runner: "vm-3",
    headSha: head,
    steps: [
      result("checkout", StepState.SUCCEEDED, { duration: 2000 }),
      result("merge-gate", StepState.FAILED, { duration: 9000, error: "the agent exited 1" }),
      result("merge", StepState.SKIPPED),
    ],
  });
  const eventsByRun = {
    run_2: [started("checkout"), output("HEAD is now at abc1234 (vm-2)\n"), started("merge-gate"), output("rating\n")],
    run_3: [started("checkout"), output("HEAD is now at abc1234 (vm-3)\n"), started("merge-gate"), output("gave up\n")],
  };

  const stitched = stitchExecution([opened, lost, retried], eventsByRun, { job: job({ state: JobState.FAILED }), isLatest: true });
  expect(stitched.status).toBe("failed");
  expect(stitched.list.map(s => [s.name, s.state, s.output])).toStrictEqual([
      ["checkout", "succeeded", ""],
      ["implement", "succeeded", ""],
      ["publish", "succeeded", ""],
      ["merge-gate", "failed", "gave up\n"],
      ["merge", "skipped", ""],
    ]);
  expect(restores(stitched.list)).toStrictEqual([["publish", "run_3", "vm-3", head, "succeeded", "HEAD is now at abc1234 (vm-3)\n"]]);
});

test("while the merge gate run waits for a runner, the attempt is queued and keeps the steps of the run before it", () => {
  const queued = run({ id: "run_2", state: RunState.QUEUED, headSha: head });

  const stitched = stitchExecution([opened, queued], {}, { job: job({ state: JobState.RUNNING }), isLatest: true });
  expect(stitched.status).toBe("queued");
  expect(stitched.list.map(s => [s.name, s.state])).toStrictEqual([["checkout", "succeeded"], ["implement", "succeeded"], ["publish", "succeeded"]]);
  expect(restores(stitched.list)).toStrictEqual([]);
  expect(stitched.orphanRestores).toStrictEqual([]);
  expect(pipeline(defaultPipeline, stitched.list, stitched.status).map(s => [s.name, s.state]), "the strip shows the merge gate run's steps to come").toStrictEqual([
      ["checkout", "succeeded"],
      ["implement", "succeeded"],
      ["publish", "succeeded"],
      ["merge-gate", "pending"],
      ["merge", "pending"],
    ]);

  // Once a runner takes it, its checkout of the head is the attempt's work in progress.
  const checkingOut = stitchExecution([opened, run({ id: "run_2", state: RunState.RUNNING, runner: "vm-2", headSha: head })], { run_2: [started("checkout")] }, { job: job({ state: JobState.RUNNING }), isLatest: true });
  expect(checkingOut.status).toBe("running");
  expect(checkingOut.activeRestore && [checkingOut.activeRestore.runId, checkingOut.activeRestore.head, checkingOut.activeRestore.state]).toStrictEqual(["run_2", head, "running"]);
  expect(checkingOut.list.map(s => s.state), "no step of the first run turns back to running").toStrictEqual(["succeeded", "succeeded", "succeeded"]);
});

test("stitchExecution merges gate-resumed steps, preserves pre-gate logs, and tucks resumed checkout into restore", () => {
  const run1 = run({
    id: "run_1",
    state: RunState.WAITING,
    runner: "vm-1",
    startedAt: "2026-11-29T10:00:00Z",
    endedAt: "2026-11-29T10:00:34Z",
    steps: [
      result("checkout", StepState.SUCCEEDED, { duration: 4000 }),
      result("plan", StepState.SUCCEEDED, { duration: 30000, tokens: 12000n, costUsd: 0.12 }),
      result("approve-plan", StepState.WAITING, { kind: StepKind.GATE }),
      result("implement", StepState.SKIPPED),
      result("publish", StepState.SKIPPED),
    ],
  });
  const run2 = run({
    id: "run_2",
    state: RunState.SUCCEEDED,
    runner: "vm-2",
    resumeFromStep: "implement",
    startedAt: "2026-11-29T12:00:00Z",
    endedAt: "2026-11-29T12:01:02Z",
    steps: [
      result("checkout", StepState.SUCCEEDED, { duration: 2000 }),
      result("plan", StepState.SKIPPED, { resumed: true }),
      result("approve-plan", StepState.SKIPPED, { kind: StepKind.GATE, resumed: true }),
      result("implement", StepState.SUCCEEDED, { duration: 50000, tokens: 30000n, costUsd: 0.3 }),
      result("publish", StepState.SUCCEEDED, { duration: 10000 }),
    ],
  });
  const eventsByRun = {
    run_1: [started("checkout"), output("original clone\n"), started("plan"), output("wrote spec\n")],
    run_2: [started("checkout"), output("Switched to a new branch 'jidoka/j_1'\n"), started("implement"), output("implemented feature\n"), started("publish"), output("opened PR\n")],
  };
  const approved = job({ state: JobState.DONE, gate: { decision: GateDecision.APPROVED, decidedBy: "alice", reason: "Looks solid" } });
  const history = [historyEntry({ kind: HistoryKind.COMMENT, author: "alice", body: 'Approved gate "approve-plan": Looks solid', createdAt: "2026-11-29T11:59:55Z" })];

  const stitched = stitchExecution([run1, run2], eventsByRun, { job: approved, history, isLatest: true });
  expect(stitched.status).toBe("succeeded");
  expect(stitched.activeRestore).toBe(null);
  expect(stitched.list.map(s => [s.name, s.state, s.durationMillis ?? null])).toStrictEqual([
      ["checkout", "succeeded", 4000],
      ["plan", "succeeded", 30000],
      ["approve-plan", "approved", null],
      ["implement", "succeeded", 50000],
      ["publish", "succeeded", 10000],
    ]);
  expect(stitched.list[0].output, "step-1 checkout keeps original pre-gate logs").toBe("original clone\n");
  expect(stitched.list[1].output, "pre-gate step keeps original logs").toBe("wrote spec\n");
  expect(stitched.list[2].decidedBy).toBe("alice");
  expect(stitched.list[2].reason).toBe("Looks solid");
  expect(gateDecisionNote(stitched.list[2])).toBe("by alice: Looks solid");
  expect(stitched.list[2].restore?.runner).toBe("vm-2");
  expect(stitched.list[2].restore?.state).toBe("succeeded");
  expect(stitched.list[2].restore?.durationMillis).toBe(2000);
  expect(stitched.list[2].restore?.output).toBe("Switched to a new branch 'jidoka/j_1'\n");
  expect(stitched.list[3].output).toBe("implemented feature\n");
  // Active duration sums 34s + 62s = 1m 36s, excluding the 2h gate pause.
  expect(executionDuration([run1, run2])).toBe("1m 36s");
});

test("stitchExecution keeps step-1 checkout green while resumed checkout runs, and surfaces restore failure", () => {
  const run1 = run({
    id: "run_1",
    state: RunState.WAITING,
    runner: "vm-1",
    steps: [
      result("checkout", StepState.SUCCEEDED, { duration: 3000 }),
      result("approve", StepState.WAITING, { kind: StepKind.GATE }),
      result("deploy", StepState.SKIPPED),
    ],
  });
  const approvedByBob = (state: JobState) => job({ state, gate: { decision: GateDecision.APPROVED, decidedBy: "bob" } });

  // While resumed checkout is running: checkout stays succeeded, activeRestore is set, deploy is pending.
  const runningRun2 = run({ id: "run_2", state: RunState.RUNNING, runner: "vm-2", resumeFromStep: "deploy" });
  const restoring = stitchExecution(
    [run1, runningRun2],
    {
      run_1: [started("checkout"), output("initial clone\n")],
      run_2: [started("checkout"), output("Switched to a new branch\n")],
    },
    { job: approvedByBob(JobState.RUNNING), isLatest: true },
  );
  expect(restoring.status).toBe("running");
  expect(restoring.list[0].state).toBe("succeeded");
  expect(restoring.list[0].output).toBe("initial clone\n");
  expect(restoring.list[1].state).toBe("approved");
  expect(restoring.list[2].state).toBe("pending");
  expect(restoring.activeRestore).toBeTruthy();
  expect(restoring.activeRestore?.state).toBe("running");
  expect(restoring.activeRestore?.output).toBe("Switched to a new branch\n");

  // If resumed checkout fails: restore records the failure while step-1 checkout stays green.
  const failedRun2 = run({
    id: "run_2",
    state: RunState.FAILED,
    runner: "vm-2",
    resumeFromStep: "deploy",
    steps: [
      result("checkout", StepState.FAILED, { duration: 1200, error: "git fetch failed" }),
      result("approve", StepState.SKIPPED, { kind: StepKind.GATE, resumed: true }),
      result("deploy", StepState.SKIPPED),
    ],
  });
  const failed = stitchExecution(
    [run1, failedRun2],
    {
      run_1: [started("checkout"), output("initial clone\n")],
      run_2: [started("checkout"), output("fatal: could not read from remote\n")],
    },
    { job: approvedByBob(JobState.FAILED), isLatest: true },
  );
  expect(failed.status).toBe("failed");
  expect(failed.list[0].state).toBe("succeeded");
  expect(failed.list[1].restore?.state).toBe("failed");
  expect(failed.list[1].restore?.error).toBe("git fetch failed");
  expect(failed.list[2].state).toBe("skipped");
});

test("stitchExecution handles multi-gate pipelines and denied or timed-out gates", () => {
  const run1 = run({
    id: "run_1",
    state: RunState.WAITING,
    endedAt: "2026-11-29T10:01:00Z",
    steps: [
      result("checkout", StepState.SUCCEEDED, { duration: 2000 }),
      result("gate1", StepState.WAITING, { kind: StepKind.GATE }),
      result("work", StepState.SKIPPED),
      result("gate2", StepState.SKIPPED, { kind: StepKind.GATE }),
      result("ship", StepState.SKIPPED),
    ],
  });
  const run2 = run({
    id: "run_2",
    state: RunState.WAITING,
    resumeFromStep: "work",
    startedAt: "2026-11-29T10:05:00Z",
    endedAt: "2026-11-29T10:06:00Z",
    steps: [
      result("checkout", StepState.SUCCEEDED, { duration: 1000 }),
      result("gate1", StepState.SKIPPED, { kind: StepKind.GATE, resumed: true }),
      result("work", StepState.SUCCEEDED, { duration: 40000 }),
      result("gate2", StepState.WAITING, { kind: StepKind.GATE }),
      result("ship", StepState.SKIPPED),
    ],
  });
  const run3 = run({
    id: "run_3",
    state: RunState.SUCCEEDED,
    resumeFromStep: "ship",
    startedAt: "2026-11-29T10:10:00Z",
    endedAt: "2026-11-29T10:10:20Z",
    steps: [
      result("checkout", StepState.SUCCEEDED, { duration: 1000 }),
      result("gate1", StepState.SKIPPED, { kind: StepKind.GATE, resumed: true }),
      result("work", StepState.SKIPPED, { resumed: true }),
      result("gate2", StepState.SKIPPED, { kind: StepKind.GATE, resumed: true }),
      result("ship", StepState.SUCCEEDED, { duration: 15000 }),
    ],
  });
  const history = [
    historyEntry({ kind: HistoryKind.COMMENT, author: "alice", body: 'Approved gate "gate1": Plan looks good', createdAt: "2026-11-29T10:04:50Z" }),
    historyEntry({ kind: HistoryKind.COMMENT, author: "bob", body: 'Approved gate "gate2".', createdAt: "2026-11-29T10:09:50Z" }),
  ];

  const multi = stitchExecution([run1, run2, run3], {}, { job: job({ state: JobState.DONE, gate: { decision: GateDecision.APPROVED, decidedBy: "bob" } }), history, isLatest: true });
  expect(multi.list.map(s => [s.name, s.state, s.decidedBy || "", s.reason || ""])).toStrictEqual([
      ["checkout", "succeeded", "", ""],
      ["gate1", "approved", "alice", "Plan looks good"],
      ["work", "succeeded", "", ""],
      ["gate2", "approved", "bob", ""],
      ["ship", "succeeded", "", ""],
    ]);
  expect(multi.list[1].restore && multi.list[3].restore, "each approved gate carries its restore detail").toBeTruthy();

  // Denied gate resolves to denied instead of stale waiting.
  const denied = stitchExecution([run1], {}, { job: job({ state: JobState.CANCELLED, gate: { decision: GateDecision.DENIED, decidedBy: "carol", reason: "Not ready" } }), isLatest: true });
  expect(denied.status).toBe("denied");
  expect(denied.list[1].state).toBe("denied");
  expect(denied.list[1].decidedBy).toBe("carol");
  expect(denied.list[1].reason).toBe("Not ready");
  expect(denied.list[2].state).toBe("skipped");

  // Timed-out gate resolves to timed_out.
  const timedOut = stitchExecution([run1], {}, { job: job({ state: JobState.CANCELLED, gate: { decision: GateDecision.TIMED_OUT } }), isLatest: true });
  expect(timedOut.status).toBe("timed_out");
  expect(timedOut.list[1].state).toBe("timed_out");
  expect(stepTime(timedOut.list[1])).toBe("");
});

test("stitchExecution parses dotted denier names and keeps gate outcome entries scoped to their attempt window", () => {
  const attempt1 = run({
    id: "run_1",
    state: RunState.WAITING,
    startedAt: "2026-11-29T10:00:00Z",
    endedAt: "2026-11-29T10:01:00Z",
    steps: [
      result("checkout", StepState.SUCCEEDED, { duration: 2000 }),
      result("approve", StepState.WAITING, { kind: StepKind.GATE }),
      result("deploy", StepState.SKIPPED),
    ],
  });
  const message = (body: string, createdAt: string) => historyEntry({ kind: HistoryKind.MESSAGE, author: "jidoka", body, createdAt });

  // Dotted email denier with reason on a prior attempt.
  const deniedWithEmail = stitchExecution([attempt1], {}, {
    job: job({ state: JobState.DONE }),
    history: [message("Denied by alice@example.com: Needs security review.", "2026-11-29T10:02:00Z")],
    isLatest: false,
    nextExecutionStartedAt: at("2026-11-29T10:05:00Z"),
  });
  expect(deniedWithEmail.status).toBe("denied");
  expect(deniedWithEmail.list[1].state).toBe("denied");
  expect(deniedWithEmail.list[1].decidedBy).toBe("alice@example.com");
  expect(deniedWithEmail.list[1].reason).toBe("Needs security review.");

  // Dotted username denier without reason on a prior attempt.
  const deniedWithDottedUser = stitchExecution([attempt1], {}, {
    job: job({ state: JobState.DONE }),
    history: [message("Denied by alice.smith.", "2026-11-29T10:02:00Z")],
    isLatest: false,
    nextExecutionStartedAt: at("2026-11-29T10:05:00Z"),
  });
  expect(deniedWithDottedUser.status).toBe("denied");
  expect(deniedWithDottedUser.list[1].state).toBe("denied");
  expect(deniedWithDottedUser.list[1].decidedBy).toBe("alice.smith");
  expect(deniedWithDottedUser.list[1].reason).toBe("");

  // Attempt 1 was cancelled before Attempt 2 started; Attempt 2 was denied later.
  // Attempt 1 must not borrow Attempt 2's denial from outside its [endedAt, nextExecutionStartedAt] window.
  const cancelledBeforeRetry = stitchExecution([attempt1], {}, {
    job: job({ state: JobState.CANCELLED, gate: { decision: GateDecision.DENIED, decidedBy: "bob", reason: "Second attempt rejected" } }),
    history: [message("Denied by bob: Second attempt rejected", "2026-11-29T10:15:00Z")],
    isLatest: false,
    nextExecutionStartedAt: at("2026-11-29T10:10:00Z"),
  });
  expect(cancelledBeforeRetry.status).toBe("cancelled");
  expect(cancelledBeforeRetry.list[1].state).toBe("cancelled");
  expect(cancelledBeforeRetry.list[1].decidedBy).toBe("");
  expect(cancelledBeforeRetry.list[1].reason).toBe("");
});

test("stitchExecution only marks approved waiting runs as queued/pending while the job is running", () => {
  const waitingRun = run({
    id: "run_1",
    state: RunState.WAITING,
    startedAt: "2026-11-29T10:00:00Z",
    endedAt: "2026-11-29T10:01:00Z",
    steps: [
      result("checkout", StepState.SUCCEEDED, { duration: 2000 }),
      result("approve", StepState.WAITING, { kind: StepKind.GATE }),
      result("deploy", StepState.SKIPPED),
    ],
  });
  const approvedByAlice = (state: JobState) => job({ state, gate: { decision: GateDecision.APPROVED, decidedBy: "alice", reason: "Ship it" } });

  const resuming = stitchExecution([waitingRun], {}, { job: approvedByAlice(JobState.RUNNING), isLatest: true });
  expect(resuming.status).toBe("queued");
  expect(resuming.list[1].state).toBe("approved");
  expect(resuming.list[2].state).toBe("pending");

  const cancelledAfterApproval = stitchExecution([waitingRun], {}, { job: approvedByAlice(JobState.CANCELLED), isLatest: true });
  expect(cancelledAfterApproval.status).toBe("cancelled");
  expect(cancelledAfterApproval.list[1].state).toBe("approved");
  expect(cancelledAfterApproval.list[2].state).toBe("skipped");
});
