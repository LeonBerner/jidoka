import assert from "node:assert/strict";
import test from "node:test";
import { testVite } from "./test-vite.js";
import { contract } from "./test-fixtures.js";

async function load() {
  const server = await testVite();
  const [stepLog, api] = await Promise.all([server.ssrLoadModule("/src/step-log.ts"), contract()]);
  return { ...stepLog, ...api };
}

const { executionDuration, gateDecisionNote, groupExecutions, latestAction, noStepsNote, outputLimit, pipeline, pollEvents, runSpend, spend, stepStateName, stepTime, steps, stitchExecution, blankStep, runStatus, ...api } = await load();
const { RunState, StepState, StepKind, GateDecision, JobState, HistoryKind, job, run, step, historyEntry, pipelineStep, runEvent, stepStarted, processOutput } = api;

const output = (text, stream) => processOutput(text, stream);
const started = name => stepStarted(name, "2026-11-17T21:24:57Z");
const result = (name, state, extra = {}) => step({ name, state, ...extra });

test("each step keeps what it printed", () => {
  const events = [started("checkout"), output("Switched to a new branch\n", "stderr"), started("test"), output("ok  pkg\n"), output("PASS\n")];
  const results = [
    result("checkout", StepState.SUCCEEDED, { duration: 5088 }),
    result("test", StepState.FAILED, { duration: 900, error: "command exited with status 1" }),
    result("publish", StepState.SKIPPED),
  ];
  assert.deepEqual(steps(events, results, RunState.FAILED).map(({ name, output, state, error }) => ({ name, output, state, error })), [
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
  assert.equal(checkout.durationMillis, 5088);
  assert.equal(checkout.tokens, 12000);
  assert.equal(checkout.costUsd, 0.12);
  assert.equal(checkout.kind, StepKind.COMMAND);
  assert.equal(resumed.resumed, true);
  assert.equal(resumed.durationMillis, undefined, "a step with no duration has none, not zero");
  assert.equal(resumed.tokens, undefined);
});

test("a step state of the API reads as one word, in a single table", () => {
  const words = Object.fromEntries(Object.entries(StepState).filter(([, value]) => typeof value === "number").map(([name, value]) => [name, stepStateName(value)]));
  assert.deepEqual(words, {
    UNSPECIFIED: "unknown", PENDING: "pending", RUNNING: "running", SUCCEEDED: "succeeded", FAILED: "failed", SKIPPED: "skipped",
    WAITING: "waiting", APPROVED: "approved", DENIED: "denied", TIMED_OUT: "timed_out", CANCELLED: "cancelled", HELD: "held", UNKNOWN: "unknown",
  });
  assert.deepEqual(Object.values(RunState).filter(value => typeof value === "number").map(runStatus), ["unknown", "queued", "running", "waiting", "succeeded", "failed", "cancelled", "timed_out", "interrupted"]);
});

test("a run from before the steps runner keeps its stage output", () => {
  const events = [runEvent({ type: "stage.started", message: "name=unit tests kind=script" }), output("ok\n"), runEvent({ type: "stage.started", message: "name=agent kind=agent" }), output("{}")];
  const results = [result("unit tests", StepState.SUCCEEDED), result("agent", StepState.SUCCEEDED)];
  assert.deepEqual(steps(events, results, RunState.SUCCEEDED).map(step => [step.name, step.output]), [["unit tests", "ok\n"], ["agent", "{}"]]);
});

test("while a run is going its last step is the one running", () => {
  const going = steps([started("checkout"), started("plan"), output("thinking")], [], RunState.RUNNING);
  assert.deepEqual(going.map(step => [step.name, step.state]), [["checkout", "succeeded"], ["plan", "running"]]);
  assert.deepEqual(steps([started("checkout"), started("plan")], [], RunState.FAILED).map(step => step.state), ["unknown", "unknown"], "a run that ended says nothing about a step it recorded no result for");
});

test("a step keeps the end of long output", () => {
  const [kept] = steps([started("test"), output("a".repeat(outputLimit)), output("the failure")], [], RunState.RUNNING);
  assert.equal(kept.output.length, outputLimit);
  assert.ok(kept.output.endsWith("the failure"));
});

test("200 kB of output keeps its last 64 kB and says it was trimmed", () => {
  const chunk = `${"x".repeat(1023)}\n`;
  const events = [started("test"), ...Array.from({ length: 200 }, () => output(chunk)), output("the failure\n")];
  const [long] = steps(events, [result("test", StepState.FAILED)], RunState.FAILED);
  assert.equal(long.output.length, outputLimit);
  assert.ok(long.output.endsWith("the failure\n"));
  assert.equal(long.trimmed, true);
  const [short] = steps([started("test"), output("ok\n")], [result("test", StepState.SUCCEEDED)], RunState.SUCCEEDED);
  assert.equal(short.trimmed, false);
});

test("a multibyte character split across chunks decodes whole", () => {
  const bytes = Buffer.from("é");
  const events = [started("plan"), output(new Uint8Array(bytes.subarray(0, 1))), output(new Uint8Array(bytes.subarray(1)))];
  assert.equal(steps(events, [], RunState.RUNNING)[0].output, "é");
});

test("the bytes of an event are its output, each stream decoded on its own", () => {
  const events = [started("plan"), output("out ", "stdout"), output("err\n", "stderr"), output("done\n", "stdout"), runEvent({ type: "process.exit", message: "ignored", data: new TextEncoder().encode("not output") })];
  assert.equal(steps(events, [], RunState.RUNNING)[0].output, "out err\ndone\n");
  assert.equal(steps([output("before any step\n")], [], RunState.RUNNING).length, 0, "output before a step starts belongs to none");
});

test("a step starts when its first event says so", () => {
  const [plan] = steps([stepStarted("plan", "2026-11-19T15:00:00Z")], [], RunState.RUNNING);
  assert.equal(plan.startedAt, Date.parse("2026-11-19T15:00:00Z"));
  const [untimed] = steps([runEvent({ type: "step.started", message: "name=plan" })], [], RunState.RUNNING);
  assert.equal(untimed.startedAt, undefined, "an event with no time starts no clock");
});

test("events stop being polled once a run has ended", () => {
  assert.equal(pollEvents(run({ state: RunState.RUNNING })), true);
  assert.equal(pollEvents(run({ state: RunState.QUEUED })), true);
  assert.equal(pollEvents(run({ state: RunState.SUCCEEDED, endedAt: "2026-11-17T21:24:57Z" })), false);
  assert.equal(pollEvents(run({ state: RunState.CANCELLED })), true);
  assert.equal(pollEvents(run({ state: RunState.CANCELLED, endedAt: "2026-11-17T21:24:57Z" })), false);
  assert.equal(pollEvents(undefined), false);
});

test("the pipeline shows every step it plans, and the ones not reached yet", () => {
  const planned = names => names.map(name => pipelineStep({ name }));
  const ran = [blankStep("checkout", "succeeded"), blankStep("plan", "running")];
  assert.deepEqual(pipeline(planned(["checkout", "plan", "test"]), ran, "running").map(step => [step.name, step.state]), [["checkout", "succeeded"], ["plan", "running"], ["test", "pending"]]);
  assert.deepEqual(pipeline(planned(["checkout", "plan", "test"]), [], "").map(step => step.state), ["pending", "pending", "pending"]);
  assert.deepEqual(pipeline(planned(["checkout", "test"]), [blankStep("checkout", "failed")], "failed").map(step => step.state), ["failed", "skipped"]);
  assert.deepEqual(pipeline(planned(["new"]), [blankStep("old", "succeeded")], "succeeded").map(step => step.name), ["old"]);
});

test("the latest action is the last line agent-log marked as one", () => {
  assert.equal(latestAction("Claude Code started\n▸ Read go.mod\nThinking it over\n▸ Run go test ./...\nok\n"), "Run go test ./...");
  assert.equal(latestAction("plain output\n"), "");
  assert.equal(latestAction(), "");
});

test("a running step counts up from when it started, and an ended one shows how long it took", () => {
  const start = Date.parse("2026-11-19T15:00:00Z");
  assert.equal(stepTime({ state: "running", startedAt: start }, start + 192000), "3m 12s");
  assert.equal(stepTime({ state: "succeeded", startedAt: start, durationMillis: 45000 }, start + 999999), "45s");
  assert.equal(stepTime({ state: "waiting", durationMillis: 0 }, start + 999999), "");
  assert.equal(stepTime({ state: "pending" }), "");
  assert.equal(stepTime({ state: "timed_out", kind: StepKind.GATE, durationMillis: 5000 }), "", "a gate that timed out has no run time");
  assert.equal(stepTime({ state: "timed_out", kind: StepKind.COMMAND, durationMillis: 5000 }), "5s");
});

test("pipeline names each step's agents, from the run once it ran and the pipeline before", () => {
  const review = { name: "review", harness: "agy", model: "gemini-4-neon-high" };
  const implement = { name: "implement", harness: "claude" };
  const planned = [pipelineStep({ name: "checkout" }), pipelineStep({ name: "implement", agents: [implement] }), pipelineStep({ name: "review", agents: [review] })];
  const agents = list => list.map(step => step.agents.map(({ name, harness, model }) => ({ name, harness, model })));
  const withModel = { ...implement, model: "opus" };
  const ran = [
    { ...blankStep("checkout", "succeeded"), agents: [] },
    { ...blankStep("implement", "succeeded"), agents: [withModel] },
  ];
  assert.deepEqual(agents(pipeline(planned, ran, "running")), [[], [{ ...withModel }], [{ ...review }]]);
  const recorded = steps([], [result("review", StepState.SUCCEEDED, { agents: [review] })], RunState.SUCCEEDED);
  assert.deepEqual(recorded[0].agents.map(agent => agent.name), ["review"]);
  const going = steps([runEvent({ type: "stage.started", message: "name=implement kind=agent" }), runEvent({ type: "stage.started", message: "name=review kind=agent" })], [], RunState.RUNNING);
  assert.deepEqual(agents(pipeline(planned, going, "running")).map(list => list.map(agent => agent.name)), [[], ["implement"], ["review"]]);
  // A step that ran and called no agent, such as one that skipped a branch, shows none.
  const none = steps([], [result("checkout", StepState.SUCCEEDED), result("implement", StepState.SUCCEEDED), result("review", StepState.FAILED)], RunState.FAILED);
  assert.deepEqual(agents(pipeline(planned, none, "failed")), [[], [], []]);
});

test("spend never shows an unreported cost as free", () => {
  assert.equal(spend({ tokens: 394651, costUsd: 0.42 }), "395k tokens · $0.42");
  assert.equal(spend({ tokens: 524789, costUnknown: true }), "525k tokens · cost not reported");
  assert.equal(spend({ tokens: 60000, costUsd: 0.2, costUnknown: true }), "60k tokens · $0.20+");
  assert.equal(spend({ tokens: 12000n }), "12k tokens", "the API sends tokens as a bigint");
  assert.equal(spend({}), "");
  const results = [step({ name: "checkout" }), step({ name: "implement", tokens: 394651n, costUsd: 0.42 }), step({ name: "review", tokens: 524789n, costUnknown: true }), step({ name: "publish", tokens: 159671n, costUsd: 0.26 })];
  assert.equal(runSpend(results), "1.1M tokens · $0.68+");
  assert.equal(runSpend([step({ name: "review", tokens: 10n, costUnknown: true })]), "10 tokens · cost not reported");
  assert.equal(runSpend([]), "");
  const [review] = steps([], [result("review", StepState.SUCCEEDED, { tokens: 10n, costUnknown: true })], RunState.SUCCEEDED);
  assert.equal(review.costUnknown, true);
  assert.equal(review.tokens, 10);
});

test("a run with no steps says why, and never waits forever on a finished run", () => {
  assert.equal(noStepsNote("queued", false), "No step has started.");
  assert.equal(noStepsNote("running", false), "Loading steps");
  assert.equal(noStepsNote("running", true), "No step has started.");
  assert.equal(noStepsNote("failed", false), "Loading steps");
  assert.equal(noStepsNote("failed", true), "No steps ran.");
  assert.equal(noStepsNote("cancelled", true), "No steps ran.");
});

const attempt = groups => groups.map(g => [g.number, g.runs.map(r => r.id)]);

test("groupExecutions stitches gate-resumed runs into one attempt while keeping genuine retries separate", () => {
  // Single gate pause + continuation -> 1 execution.
  assert.deepEqual(
    attempt(groupExecutions([
      run({ id: "run_1", state: RunState.WAITING }),
      run({ id: "run_2", state: RunState.SUCCEEDED, resumeFromStep: "implement" }),
    ])),
    [[1, ["run_1", "run_2"]]],
  );

  // Multi-gate pipeline -> 1 execution across all 3 runs.
  assert.deepEqual(
    attempt(groupExecutions([
      run({ id: "run_1", state: RunState.WAITING }),
      run({ id: "run_2", state: RunState.WAITING, resumeFromStep: "implement" }),
      run({ id: "run_3", state: RunState.RUNNING, resumeFromStep: "deploy" }),
    ])),
    [[1, ["run_1", "run_2", "run_3"]]],
  );

  // Failed run + checkpoint retry -> 2 separate attempts.
  assert.deepEqual(
    attempt(groupExecutions([
      run({ id: "run_1", state: RunState.FAILED }),
      run({ id: "run_2", state: RunState.SUCCEEDED, resumeFromStep: "review" }),
    ])),
    [[1, ["run_1"]], [2, ["run_2"]]],
  );

  // Manual rerun / PR Steward requeue -> 2 separate attempts.
  assert.deepEqual(
    attempt(groupExecutions([
      run({ id: "run_1", state: RunState.SUCCEEDED }),
      run({ id: "run_2", state: RunState.RUNNING }),
    ])),
    [[1, ["run_1"]], [2, ["run_2"]]],
  );

  // Gate-resumed execution that fails, then retried from failed step -> Attempt 1 = [r1, r2], Attempt 2 = [r3].
  assert.deepEqual(
    attempt(groupExecutions([
      run({ id: "run_1", state: RunState.WAITING }),
      run({ id: "run_2", state: RunState.FAILED, resumeFromStep: "implement" }),
      run({ id: "run_3", state: RunState.SUCCEEDED, resumeFromStep: "implement" }),
    ])),
    [[1, ["run_1", "run_2"]], [2, ["run_3"]]],
  );

  // Denied gate followed by full Run again (no resumeFromStep) -> 2 separate attempts.
  assert.deepEqual(
    attempt(groupExecutions([
      run({ id: "run_1", state: RunState.WAITING }),
      run({ id: "run_2", state: RunState.RUNNING }),
    ])),
    [[1, ["run_1"]], [2, ["run_2"]]],
  );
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
    run_2: [started("checkout"), output("Switched to a new branch 'jidoka/t_1'\n"), started("implement"), output("implemented feature\n"), started("publish"), output("opened PR\n")],
  };
  const approved = job({ state: JobState.DONE, gate: { decision: GateDecision.APPROVED, decidedBy: "alice", reason: "Looks solid" } });
  const history = [historyEntry({ kind: HistoryKind.COMMENT, author: "alice", body: 'Approved gate "approve-plan": Looks solid', createdAt: "2026-11-29T11:59:55Z" })];

  const stitched = stitchExecution([run1, run2], eventsByRun, { job: approved, history, isLatest: true });
  assert.equal(stitched.status, "succeeded");
  assert.equal(stitched.activeRestore, null);
  assert.deepEqual(
    stitched.list.map(s => [s.name, s.state, s.durationMillis ?? null]),
    [
      ["checkout", "succeeded", 4000],
      ["plan", "succeeded", 30000],
      ["approve-plan", "approved", null],
      ["implement", "succeeded", 50000],
      ["publish", "succeeded", 10000],
    ],
  );
  assert.equal(stitched.list[0].output, "original clone\n", "step-1 checkout keeps original pre-gate logs");
  assert.equal(stitched.list[1].output, "wrote spec\n", "pre-gate step keeps original logs");
  assert.equal(stitched.list[2].decidedBy, "alice");
  assert.equal(stitched.list[2].reason, "Looks solid");
  assert.equal(gateDecisionNote(stitched.list[2]), "by alice: Looks solid");
  assert.equal(stitched.list[2].restore.runner, "vm-2");
  assert.equal(stitched.list[2].restore.state, "succeeded");
  assert.equal(stitched.list[2].restore.durationMillis, 2000);
  assert.equal(stitched.list[2].restore.output, "Switched to a new branch 'jidoka/t_1'\n");
  assert.equal(stitched.list[3].output, "implemented feature\n");
  // Active duration sums 34s + 62s = 1m 36s, excluding the 2h gate pause.
  assert.equal(executionDuration([run1, run2]), "1m 36s");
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
  const approvedByBob = state => job({ state, gate: { decision: GateDecision.APPROVED, decidedBy: "bob" } });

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
  assert.equal(restoring.status, "running");
  assert.equal(restoring.list[0].state, "succeeded");
  assert.equal(restoring.list[0].output, "initial clone\n");
  assert.equal(restoring.list[1].state, "approved");
  assert.equal(restoring.list[2].state, "pending");
  assert.ok(restoring.activeRestore);
  assert.equal(restoring.activeRestore.state, "running");
  assert.equal(restoring.activeRestore.output, "Switched to a new branch\n");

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
  assert.equal(failed.status, "failed");
  assert.equal(failed.list[0].state, "succeeded");
  assert.equal(failed.list[1].restore.state, "failed");
  assert.equal(failed.list[1].restore.error, "git fetch failed");
  assert.equal(failed.list[2].state, "skipped");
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
  assert.deepEqual(
    multi.list.map(s => [s.name, s.state, s.decidedBy || "", s.reason || ""]),
    [
      ["checkout", "succeeded", "", ""],
      ["gate1", "approved", "alice", "Plan looks good"],
      ["work", "succeeded", "", ""],
      ["gate2", "approved", "bob", ""],
      ["ship", "succeeded", "", ""],
    ],
  );
  assert.ok(multi.list[1].restore && multi.list[3].restore, "each approved gate carries its restore detail");

  // Denied gate resolves to denied instead of stale waiting.
  const denied = stitchExecution([run1], {}, { job: job({ state: JobState.CANCELLED, gate: { decision: GateDecision.DENIED, decidedBy: "carol", reason: "Not ready" } }), isLatest: true });
  assert.equal(denied.status, "denied");
  assert.equal(denied.list[1].state, "denied");
  assert.equal(denied.list[1].decidedBy, "carol");
  assert.equal(denied.list[1].reason, "Not ready");
  assert.equal(denied.list[2].state, "skipped");

  // Timed-out gate resolves to timed_out.
  const timedOut = stitchExecution([run1], {}, { job: job({ state: JobState.CANCELLED, gate: { decision: GateDecision.TIMED_OUT } }), isLatest: true });
  assert.equal(timedOut.status, "timed_out");
  assert.equal(timedOut.list[1].state, "timed_out");
  assert.equal(stepTime(timedOut.list[1]), "");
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
  const message = (body, createdAt) => historyEntry({ kind: HistoryKind.MESSAGE, author: "jidoka", body, createdAt });

  // Dotted email denier with reason on a prior attempt.
  const deniedWithEmail = stitchExecution([attempt1], {}, {
    job: job({ state: JobState.DONE }),
    history: [message("Denied by alice@example.com: Needs security review.", "2026-11-29T10:02:00Z")],
    isLatest: false,
    nextExecutionStartedAt: api.at("2026-11-29T10:05:00Z"),
  });
  assert.equal(deniedWithEmail.status, "denied");
  assert.equal(deniedWithEmail.list[1].state, "denied");
  assert.equal(deniedWithEmail.list[1].decidedBy, "alice@example.com");
  assert.equal(deniedWithEmail.list[1].reason, "Needs security review.");

  // Dotted username denier without reason on a prior attempt.
  const deniedWithDottedUser = stitchExecution([attempt1], {}, {
    job: job({ state: JobState.DONE }),
    history: [message("Denied by alice.smith.", "2026-11-29T10:02:00Z")],
    isLatest: false,
    nextExecutionStartedAt: api.at("2026-11-29T10:05:00Z"),
  });
  assert.equal(deniedWithDottedUser.status, "denied");
  assert.equal(deniedWithDottedUser.list[1].state, "denied");
  assert.equal(deniedWithDottedUser.list[1].decidedBy, "alice.smith");
  assert.equal(deniedWithDottedUser.list[1].reason, "");

  // Attempt 1 was cancelled before Attempt 2 started; Attempt 2 was denied later.
  // Attempt 1 must not borrow Attempt 2's denial from outside its [endedAt, nextExecutionStartedAt] window.
  const cancelledBeforeRetry = stitchExecution([attempt1], {}, {
    job: job({ state: JobState.CANCELLED, gate: { decision: GateDecision.DENIED, decidedBy: "bob", reason: "Second attempt rejected" } }),
    history: [message("Denied by bob: Second attempt rejected", "2026-11-29T10:15:00Z")],
    isLatest: false,
    nextExecutionStartedAt: api.at("2026-11-29T10:10:00Z"),
  });
  assert.equal(cancelledBeforeRetry.status, "cancelled");
  assert.equal(cancelledBeforeRetry.list[1].state, "cancelled");
  assert.equal(cancelledBeforeRetry.list[1].decidedBy, "");
  assert.equal(cancelledBeforeRetry.list[1].reason, "");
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
  const approvedByAlice = state => job({ state, gate: { decision: GateDecision.APPROVED, decidedBy: "alice", reason: "Ship it" } });

  const resuming = stitchExecution([waitingRun], {}, { job: approvedByAlice(JobState.RUNNING), isLatest: true });
  assert.equal(resuming.status, "queued");
  assert.equal(resuming.list[1].state, "approved");
  assert.equal(resuming.list[2].state, "pending");

  const cancelledAfterApproval = stitchExecution([waitingRun], {}, { job: approvedByAlice(JobState.CANCELLED), isLatest: true });
  assert.equal(cancelledAfterApproval.status, "cancelled");
  assert.equal(cancelledAfterApproval.list[1].state, "approved");
  assert.equal(cancelledAfterApproval.list[2].state, "skipped");
});
