import { expect, test } from "vitest";
import { utf8, GateDecision, HistoryKind, job, JobState, historyEntry, pipelineStep, processOutput, run, RunState, runnerJob, step, stepStarted, StepKind, StepState, runEvent, type Friendly, type StepResultSchema } from "@/testing/fixtures";
import { blankStep, gateDecisionNote, jobSteps, latestAction, noStepsNote, outputLimit, pipeline, repeatWords, runDuration, runSpend, runStatus, runViews, spend, stepStateName, stepTime, steps, type RunView } from "./step-log";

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

test("a running step shows the repeats its log reports, each at its last count, and an ended one its recorded repeats", () => {
  const log = [
    "▸ Run npm test", "  failed: FAIL", "  same failure 3 times: Bash",
    "▸ Read a.go", "  same result 10 times: Read",
    "▸ Run npm test", "  failed: FAIL", "  same failure 4 times: Bash",
    "▸ Run npm test", "  failed: FAIL", "  same failure 3 times: Bash",
  ].join("\n") + "\n";
  const [running] = steps([started("implement"), output(log)], [], RunState.RUNNING);
  expect(running.repeats, "a streak that started again is another repeat").toStrictEqual([
    { tool: "Bash", count: 4, failed: true },
    { tool: "Read", count: 10, failed: false },
    { tool: "Bash", count: 3, failed: true },
  ]);
  expect(running.repeats.map(repeatWords)).toStrictEqual(["Bash failed the same way 4 times", "Read got the same result 10 times", "Bash failed the same way 3 times"]);
  const [ended] = steps([started("implement"), output(log)], [result("implement", StepState.SUCCEEDED, { repeats: [{ tool: "Bash", count: 5, failed: true }] })], RunState.SUCCEEDED);
  expect(ended.repeats).toStrictEqual([{ tool: "Bash", count: 5, failed: true }]);
  const [none] = steps([started("implement"), output(log)], [result("implement", StepState.SUCCEEDED)], RunState.SUCCEEDED);
  expect(none.repeats, "a recorded result is the step's word on its repeats").toStrictEqual([]);
});

test("a step state of the API reads as one word, in a single table", () => {
  const words = Object.fromEntries(Object.entries(StepState).flatMap(([name, value]) => typeof value === "number" ? [[name, stepStateName(value)]] : []));
  expect(words).toStrictEqual({
    UNSPECIFIED: "unknown", PENDING: "pending", RUNNING: "running", SUCCEEDED: "succeeded", FAILED: "failed", SKIPPED: "skipped",
    WAITING: "waiting", APPROVED: "approved", DENIED: "denied", TIMED_OUT: "timed_out", CANCELLED: "cancelled", HELD: "held", UNKNOWN: "unknown",
  });
  expect(Object.values(RunState).filter(value => typeof value === "number").map(runStatus)).toStrictEqual(["unknown", "queued", "running", "waiting", "succeeded", "failed", "cancelled", "timed_out", "interrupted"]);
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
  expect(pipeline(planned(["checkout", "plan", "test"]), ran).map(step => [step.name, step.state])).toStrictEqual([["checkout", "succeeded"], ["plan", "running"], ["test", "pending"]]);
  expect(pipeline(planned(["checkout", "plan", "test"]), []).map(step => step.state)).toStrictEqual(["pending", "pending", "pending"]);
  expect(pipeline(planned(["new"]), [blankStep("old", "succeeded")]).map(step => step.name)).toStrictEqual(["old"]);
  expect(pipeline([], ran).map(step => step.name), "with no pipeline, the steps that ran").toStrictEqual(["checkout", "plan"]);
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

test("a run's steps name their agents, from the run once it ran and the pipeline before", () => {
  const review = { name: "review", harness: "agy", model: "gemini-4-neon-high" };
  const implement = { name: "implement", harness: "claude" };
  const planned = [pipelineStep({ name: "checkout" }), pipelineStep({ name: "implement", agents: [implement] }), pipelineStep({ name: "review", agents: [review] })];
  const agents = (views: RunView[]) => views[0].steps.map(each => (each.agents ?? []).map(({ name, harness, model }) => ({ name, harness, model })));
  const withModel = { ...implement, model: "opus" };

  const going = run({ id: "run_1", state: RunState.RUNNING });
  const events = { run_1: [started("implement")] };
  expect(agents(runViews([going], events, { planned })), "while it goes, the pipeline's").toStrictEqual([[], [{ ...implement, model: "" }], [{ ...review }]]);

  const ran = run({ id: "run_1", state: RunState.SUCCEEDED, steps: [result("checkout", StepState.SUCCEEDED), result("implement", StepState.SUCCEEDED, { agents: [withModel] }), result("review", StepState.SKIPPED)] });
  expect(agents(runViews([ran], {}, { planned })), "once it ran, its own, and the pipeline's for a step it skipped").toStrictEqual([[], [{ ...withModel }], [{ ...review }]]);

  const none = run({ id: "run_1", state: RunState.FAILED, steps: [result("checkout", StepState.SUCCEEDED), result("implement", StepState.SUCCEEDED), result("review", StepState.FAILED)] });
  expect(agents(runViews([none], {}, { planned }))).toStrictEqual([[], [], []]);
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

const head = "abc1234def5678901234567890abcdef12345678";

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
const shape = (views: RunView[]) => views.map(view => [view.number, view.mergeGate, view.outcome, view.steps.map(step => `${step.name}:${step.state}`)]);

test("every run is its own, numbered from the first, and a merge gate run is one with its own steps and log", () => {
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
  const views = runViews([opened, mergeGate], eventsByRun, { job: job({ state: JobState.DONE }), planned: defaultPipeline });
  expect(shape(views)).toStrictEqual([
    [1, false, "succeeded", ["checkout:succeeded", "implement:succeeded", "publish:succeeded"]],
    [2, true, "succeeded", ["checkout:succeeded", "merge-gate:succeeded", "merge:succeeded"]],
  ]);
  expect(views[0].steps[0].output, "each checkout keeps its own run's log").toBe("Cloned origin/main\n");
  expect(views[1].steps[0].output).toBe("HEAD is now at abc1234\n");

  const lost = run({ id: "run_2", state: RunState.INTERRUPTED, runner: "vm-2", headSha: head });
  const retried = run({ id: "run_3", state: RunState.FAILED, runner: "vm-3", headSha: head, failedStep: "merge-gate", steps: [result("checkout", StepState.SUCCEEDED), result("merge-gate", StepState.FAILED, { error: "the agent exited 1" }), result("merge", StepState.SKIPPED)] });
  expect(shape(runViews([opened, lost, retried], {}, { job: job({ state: JobState.FAILED }), planned: defaultPipeline }))).toStrictEqual([
    [1, false, "succeeded", ["checkout:succeeded", "implement:succeeded", "publish:succeeded"]],
    [2, true, "interrupted", []],
    [3, true, "failed", ["checkout:succeeded", "merge-gate:failed", "merge:skipped"]],
  ]);

  const rerun = run({ id: "run_2", state: RunState.SUCCEEDED, resumeFromStep: "implement", steps: [result("checkout", StepState.SUCCEEDED), result("implement", StepState.SUCCEEDED), result("publish", StepState.SUCCEEDED)] });
  expect(runViews([run({ id: "run_1", state: RunState.FAILED }), rerun]).map(view => [view.number, view.mergeGate, view.outcome])).toStrictEqual([[1, false, "failed"], [2, false, "succeeded"]]);
});

test("while the latest run goes, the steps it has not reached are pending, from where it starts", () => {
  const planned = defaultPipeline;
  const going = (init: Parameters<typeof run>[0], events: ReturnType<typeof started>[] = []) => runViews([opened, run({ id: "run_2", ...init })], { run_2: events }, { job: job({ state: JobState.RUNNING }), planned })[1];

  expect(going({ state: RunState.RUNNING }, [started("checkout"), started("implement")]).steps.map(step => `${step.name}:${step.state}`), "a run from the first step plans the whole pipeline").toStrictEqual(["checkout:succeeded", "implement:running", "publish:pending", "merge-gate:pending", "merge:pending"]);
  expect(going({ state: RunState.QUEUED, resumeFromStep: "publish" }).steps.map(step => `${step.name}:${step.state}`), "a resumed run plans checkout and the steps from where it carries on").toStrictEqual(["checkout:pending", "publish:pending", "merge-gate:pending", "merge:pending"]);
  expect(going({ state: RunState.QUEUED, headSha: head }).steps, "a merge gate run that no runner has taken has started nothing").toStrictEqual([]);
  expect(going({ state: RunState.RUNNING, headSha: head }, [started("checkout")]).steps.map(step => `${step.name}:${step.state}`), "and one that runs shows the steps it has started").toStrictEqual(["checkout:running"]);
  expect(going({ state: RunState.RUNNING }, [started("old-step")]).steps.map(step => step.name), "a run of an older pipeline shows its own steps").toStrictEqual(["old-step"]);
});

test("a run that carried on after a gate holds the steps it ran, and the gate before it was approved by the person who did", () => {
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

  const [first, second] = runViews([run1, run2], eventsByRun, { job: approved, history });
  expect(shape([first, second])).toStrictEqual([
    [1, false, "approved", ["checkout:succeeded", "plan:succeeded", "approve-plan:approved"]],
    [2, false, "succeeded", ["checkout:succeeded", "implement:succeeded", "publish:succeeded"]],
  ]);
  expect(first.gate).toBe("approve-plan");
  expect(gateDecisionNote(first.steps[2])).toBe("by alice: Looks solid");
  expect([first.steps[0].output, first.steps[1].output], "the first run keeps what it printed").toStrictEqual(["original clone\n", "wrote spec\n"]);
  expect(second.steps[0].output, "the run that carried on keeps its own checkout").toBe("Switched to a new branch 'jidoka/j_1'\n");
  expect([runDuration(run1), runDuration(run2)], "each run counts its own time, not the wait at the gate").toStrictEqual(["34s", "1m 2s"]);
});

test("a run sent back from its gate says who sent it back and why, and the steps from there run again", () => {
  const planned = ["checkout", "plan", "implement", "approve", "publish"].map(name => pipelineStep({ name }));
  const atGate = [result("implement", StepState.SUCCEEDED, { duration: 9000 }), result("approve", StepState.WAITING, { kind: StepKind.GATE }), result("publish", StepState.SKIPPED)];
  const first = run({ id: "run_1", state: RunState.WAITING, startedAt: "2026-11-29T10:00:00Z", endedAt: "2026-11-29T10:01:00Z", steps: [result("checkout", StepState.SUCCEEDED), result("plan", StepState.SUCCEEDED), ...atGate] });
  const body = 'Sent back gate "approve" to step "implement": Two things.\n\nmain.go, line 3, not committed:\n> x\nRename it.';
  const history = [historyEntry({ kind: HistoryKind.COMMENT, author: "alice", body, createdAt: "2026-11-29T10:04:00Z" })];
  const names = (list: { name: string; state: string }[]) => list.map(step => `${step.name}:${step.state}`);

  const back = job({ state: JobState.QUEUED, gate: { decision: GateDecision.SENT_BACK, decidedBy: "alice", reason: "Two things." } });
  const before = runViews([first], {}, { job: back, history, planned })[0];
  expect([before.outcome, before.gate, names(before.steps)]).toStrictEqual(["sent_back", "approve", ["checkout:succeeded", "plan:succeeded", "implement:succeeded", "approve:sent_back"]]);
  expect(gateDecisionNote(before.steps[3])).toBe("by alice: Two things.");
  expect(names(jobSteps({ job: back, runs: [first], steps: planned, history })).at(-1), "the job still goes on").toBe("publish:pending");
  expect(names(jobSteps({ job: job({ state: JobState.CANCELLED, gate: back.gate }), runs: [first], steps: planned, history })).at(-1), "unless someone cancelled it").toBe("publish:skipped");

  const again = run({ id: "run_2", state: RunState.WAITING, resumeFromStep: "implement", startedAt: "2026-11-29T10:05:00Z", endedAt: "2026-11-29T10:06:00Z", steps: [result("checkout", StepState.SUCCEEDED), result("plan", StepState.SKIPPED, { resumed: true }), ...atGate] });
  const waiting = job({ state: JobState.WAITING, gate: { step: "approve" } });
  expect(runViews([first, again], {}, { job: waiting, history, planned }).map(view => view.outcome)).toStrictEqual(["sent_back", "waiting"]);
  expect(names(jobSteps({ job: waiting, runs: [first, again], steps: planned, history }))).toStrictEqual(["checkout:succeeded", "plan:succeeded", "implement:succeeded", "approve:waiting", "publish:pending"]);

  const queued = run({ id: "run_2", state: RunState.QUEUED, resumeFromStep: "implement" });
  expect(names(jobSteps({ job: back, runs: [first, queued], steps: planned, history })), "the steps from implement on run again").toStrictEqual(["checkout:succeeded", "plan:succeeded", "implement:pending", "approve:pending", "publish:pending"]);
});

test("each gate of a pipeline with two is approved by whoever approved it", () => {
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
  const views = runViews([run1, run2, run3], {}, { job: job({ state: JobState.DONE, gate: { decision: GateDecision.APPROVED, decidedBy: "bob" } }), history });
  expect(views.map(view => view.steps.map(step => [step.name, step.state, step.decidedBy || "", step.reason || ""]))).toStrictEqual([
    [["checkout", "succeeded", "", ""], ["gate1", "approved", "alice", "Plan looks good"]],
    [["checkout", "succeeded", "", ""], ["work", "succeeded", "", ""], ["gate2", "approved", "bob", ""]],
    [["checkout", "succeeded", "", ""], ["ship", "succeeded", "", ""]],
  ]);
});

const atGate = run({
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

test("a gate the latest run stopped at waits, is about to carry on, or was denied, timed out or cancelled", () => {
  const decided = (state: JobState, gate: NonNullable<Parameters<typeof job>[0]>["gate"] = {}) => runViews([atGate], {}, { job: job({ state, gate }) })[0];
  const gateOf = (view: RunView) => [view.outcome, view.steps.map(step => `${step.name}:${step.state}`), view.steps[1].decidedBy || "", view.steps[1].reason || ""];

  expect(gateOf(decided(JobState.WAITING)), "the steps after a gate that waits are still to come").toStrictEqual(["waiting", ["checkout:succeeded", "approve:waiting", "deploy:pending"], "", ""]);
  const toGate = run({ id: "run_1", state: RunState.WAITING, steps: [result("checkout", StepState.SUCCEEDED), result("approve", StepState.WAITING, { kind: StepKind.GATE })] });
  const planned = ["checkout", "approve", "deploy", "verify"].map(name => pipelineStep({ name }));
  expect(runViews([toGate], {}, { job: job({ state: JobState.WAITING }), planned })[0].steps.map(each => `${each.name}:${each.state}`), "and so are those of the pipeline the run did not list").toStrictEqual(["checkout:succeeded", "approve:waiting", "deploy:pending", "verify:pending"]);
  expect(gateOf(decided(JobState.RUNNING, { decision: GateDecision.APPROVED, decidedBy: "alice", reason: "Ship it" })), "approved, the job is about to carry on").toStrictEqual(["approved", ["checkout:succeeded", "approve:approved", "deploy:pending"], "alice", "Ship it"]);
  expect(gateOf(decided(JobState.CANCELLED, { decision: GateDecision.APPROVED, decidedBy: "alice" })), "approved, then cancelled before it carried on").toStrictEqual(["cancelled", ["checkout:succeeded", "approve:approved", "deploy:skipped"], "alice", ""]);
  expect(gateOf(decided(JobState.CANCELLED, { decision: GateDecision.DENIED, decidedBy: "carol", reason: "Not ready" }))).toStrictEqual(["denied", ["checkout:succeeded", "approve:denied", "deploy:skipped"], "carol", "Not ready"]);
  const timedOut = decided(JobState.CANCELLED, { decision: GateDecision.TIMED_OUT });
  expect(gateOf(timedOut)).toStrictEqual(["timed_out", ["checkout:succeeded", "approve:timed_out", "deploy:skipped"], "", ""]);
  expect(stepTime(timedOut.steps[1]), "a gate that timed out has no run time").toBe("");
});

test("an earlier run's gate is decided by what its history says between its end and the next run's start", () => {
  const message = (body: string, createdAt: string) => historyEntry({ kind: HistoryKind.MESSAGE, author: "jidoka", body, createdAt });
  const next = run({ id: "run_2", state: RunState.SUCCEEDED, startedAt: "2026-11-29T10:05:00Z" });
  const first = (history: ReturnType<typeof message>[], state = JobState.DONE, gate: NonNullable<Parameters<typeof job>[0]>["gate"] = {}) => runViews([atGate, next], {}, { job: job({ state, gate }), history })[0];

  const deniedWithEmail = first([message("Denied by alice@example.com: Needs security review.", "2026-11-29T10:02:00Z")]);
  expect([deniedWithEmail.outcome, deniedWithEmail.steps[1].state, deniedWithEmail.steps[1].decidedBy, deniedWithEmail.steps[1].reason]).toStrictEqual(["denied", "denied", "alice@example.com", "Needs security review."]);

  const deniedWithDottedUser = first([message("Denied by alice.smith.", "2026-11-29T10:02:00Z")]);
  expect([deniedWithDottedUser.steps[1].decidedBy, deniedWithDottedUser.steps[1].reason]).toStrictEqual(["alice.smith", ""]);

  const cancelledBeforeRetry = first([message("Denied by bob: Second attempt rejected", "2026-11-29T10:15:00Z")], JobState.CANCELLED, { decision: GateDecision.DENIED, decidedBy: "bob", reason: "Second attempt rejected" });
  expect([cancelledBeforeRetry.outcome, cancelledBeforeRetry.steps[1].state, cancelledBeforeRetry.steps[1].decidedBy]).toStrictEqual(["cancelled", "cancelled", ""]);
});

test("a merge step that passed while a person reviews the pull request left it open, so it is held", () => {
  const merged = run({ id: "run_1", state: RunState.SUCCEEDED, steps: [result("merge-gate", StepState.SUCCEEDED), result("merge", StepState.SUCCEEDED)] });
  expect(runViews([merged], {}, { held: true })[0].steps.map(step => step.state)).toStrictEqual(["succeeded", "held"]);
  expect(runViews([merged], {}, { held: false })[0].steps.map(step => step.state)).toStrictEqual(["succeeded", "succeeded"]);
  expect(runViews([merged, run({ id: "run_2", state: RunState.SUCCEEDED, steps: [result("merge", StepState.SUCCEEDED)] })], {}, { held: true })[0].steps.map(step => step.state), "only the latest run's merge left it open").toStrictEqual(["succeeded", "succeeded"]);
});

test("a job's steps, for a row of lamps, are its whole pipeline as its latest runs left it", () => {
  const planned = ["checkout", "implement", "review", "merge"].map(name => pipelineStep({ name }));
  const lamps = (detail: Parameters<typeof jobSteps>[0]) => jobSteps(detail).map(each => `${each.name}:${each.state}`);
  const of = (state: JobState, runs: ReturnType<typeof run>[], init: Parameters<typeof job>[0] = {}) => ({ job: job({ state, ...init }), runs, steps: planned, history: [] });

  expect(lamps(of(JobState.QUEUED, [])), "a job no runner has taken plans every step").toStrictEqual(["checkout:pending", "implement:pending", "review:pending", "merge:pending"]);
  expect(lamps(of(JobState.RUNNING, [run({ id: "run_1", state: RunState.RUNNING })])), "a run that has started no step yet").toStrictEqual(["checkout:pending", "implement:pending", "review:pending", "merge:pending"]);

  const failed = run({ id: "run_1", state: RunState.FAILED, steps: [result("checkout", StepState.SUCCEEDED), result("implement", StepState.FAILED)] });
  const passed = run({ id: "run_2", state: RunState.SUCCEEDED, steps: ["checkout", "implement", "review", "merge"].map(name => result(name, StepState.SUCCEEDED)) });
  expect(lamps(of(JobState.FAILED, [failed])), "a step an ended job never reached was skipped").toStrictEqual(["checkout:succeeded", "implement:failed", "review:skipped", "merge:skipped"]);
  expect(lamps(of(JobState.DONE, [failed, passed])), "a full rerun starts the row again").toStrictEqual(["checkout:succeeded", "implement:succeeded", "review:succeeded", "merge:succeeded"]);
  expect(lamps(of(JobState.PR_READY, [passed], { pullRequest: { number: 4 } })).at(-1), "a merge a person still has to make is held").toBe("merge:held");
  expect(lamps(of(JobState.PR_READY, [passed], { pullRequest: { number: 4, waitsForChecks: true } })).at(-1), "one that waits for checks has passed").toBe("merge:succeeded");

  const resumed = run({ id: "run_2", state: RunState.RUNNING, resumeFromStep: "implement" });
  expect(lamps(of(JobState.RUNNING, [failed, resumed])), "a run carrying on from a step adds to the run before it").toStrictEqual(["checkout:succeeded", "implement:pending", "review:pending", "merge:pending"]);
  const opened = run({ id: "run_1", state: RunState.SUCCEEDED, steps: [result("checkout", StepState.SUCCEEDED), result("implement", StepState.SUCCEEDED), result("review", StepState.SUCCEEDED)] });
  const mergeGate = run({ id: "run_2", state: RunState.SUCCEEDED, headSha: "abc1234", steps: [result("checkout", StepState.SUCCEEDED), result("merge", StepState.SUCCEEDED)] });
  expect(lamps(of(JobState.DONE, [opened, mergeGate])), "and so does a merge gate run").toStrictEqual(["checkout:succeeded", "implement:succeeded", "review:succeeded", "merge:succeeded"]);
});

test("while a run goes, the step its runner is on runs and the steps before it have passed", () => {
  const planned = ["checkout", "implement", "review", "merge"].map(name => pipelineStep({ name }));
  const detail = { job: job({ state: JobState.RUNNING }), runs: [run({ id: "run_1", state: RunState.RUNNING })], steps: planned, history: [] };
  const steps = jobSteps(detail, runnerJob({ step: "implement", stepStartedAt: "2026-11-24T11:57:00Z" }));
  expect(steps.map(each => `${each.name}:${each.state}`)).toStrictEqual(["checkout:succeeded", "implement:running", "review:pending", "merge:pending"]);
  expect(steps[1].startedAt, "since the runner says it started").toBe(Date.parse("2026-11-24T11:57:00Z"));
});
