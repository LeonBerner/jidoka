import { beforeEach, expect, test } from "vitest";
import React from "react";
import { JobPage } from "./page";
import { connectFailure, mockApi } from "@/testing/api";
import { active, buttonNamed, click, deferred, fakeTime, focus, isOff, pass, query, queryAll, render, setValue, soon } from "@/testing/dom";
import { FileChangeKind, getJob, job, JobService, JobState, run, runEvents, RunService, RunState, UserRole, type GetGateChangeResponse } from "@/testing/fixtures";

beforeEach(() => { fakeTime(); });

const refusal = "the job ran again since you read this gate; read the gate again";
const spec = { runId: "run_1", step: "approve-spec", message: "Build this spec?", waitingSince: "2026-06-01T11:00:00Z", sendBackTo: "spec" };
const production = { runId: "run_2", step: "approve-prod", message: "Deploy to production?", waitingSince: "2026-06-01T11:30:00Z", sendBackTo: "implement" };
const release = { runId: "run_3", step: "approve-release", message: "Tell the customers?", waitingSince: "2026-06-01T11:45:00Z", sendBackTo: "notes" };
type Gate = Omit<typeof spec, "runId"> & { runId?: string };

const subjects: Record<string, string> = { run_1: "Write the spec", run_2: "Build the toasts", run_3: "Write the notes" };
const changeOf = (runId: string) => ({
  runId,
  commits: [{ sha: "1a2b3c4d5e6f7a8b9c0d1a2b3c4d5e6f7a8b9c0d", subject: subjects[runId], files: [{ path: "toast.md", kind: FileChangeKind.MODIFIED, hunks: [{ oldStart: 1, newStart: 1, lines: ["+one line"] }] }] }],
});

const answerFor = (gate: Gate | undefined, runId = gate?.runId ?? "run_between") => getJob({
  job: job({ id: "j_1", title: "Fix the toasts", state: gate ? JobState.WAITING : JobState.RUNNING, ...(gate ? { gate } : {}) }),
  runs: [run({ id: runId, state: gate ? RunState.WAITING : RunState.RUNNING, startedAt: spec.waitingSince, ...(gate ? { endedAt: gate.waitingSince } : {}) })],
});

function server() {
  let now: Gate | undefined = spec;
  let seq = 1n;
  const decide = ({ runId }: { runId: string }) => {
    if (!now) return connectFailure("failed_precondition", "the job is not waiting at a gate");
    return runId && runId !== now.runId ? connectFailure("failed_precondition", refusal) : {};
  };
  const api = mockApi()
    .on(RunService.method.listRunEvents, () => runEvents())
    .on(JobService.method.getJob, () => answerFor(now))
    .on(JobService.method.getGateChange, () => changeOf(now?.runId ?? ""))
    .on(JobService.method.approveGate, decide)
    .on(JobService.method.denyGate, decide)
    .on(JobService.method.sendBackGate, decide);
  const movesTo = (gate: Gate | undefined) => { now = gate; };
  const tells = async () => {
    await soon(() => expect(api.streams(JobService.method.watchJob)).toHaveLength(1));
    seq++;
    api.streams(JobService.method.watchJob)[0].push({ seq, event: { seq, type: "run.ended" } });
    await soon(() => expect(document.querySelector("[data-gate-step]")?.textContent).toBe(now?.step));
  };
  return { api, movesTo, movesOn: () => movesTo(production), tells, shows: async (gate: Gate | undefined) => { movesTo(gate); await tells(); } };
}

const step = () => query("[data-gate-step]").textContent;
const reason = () => query<HTMLTextAreaElement>('[data-gate] textarea[aria-label="Reason"]');
const commits = () => queryAll("[data-change-commit]").map(commit => commit.textContent).join();
const alert = () => document.querySelector('[role="alert"]')?.textContent;
const readable = (typed: string) => document.body.textContent?.includes(typed) || queryAll<HTMLTextAreaElement>("textarea").some(field => field.value === typed);
const thePause = () => pass(2000);
const open = async () => {
  await render(React.createElement(JobPage, { jobID: "j_1", role: UserRole.MEMBER }));
  await soon(() => query("[data-gate]"));
};

for (const [button, call] of [["Approve", "JobService/ApproveGate"], ["Deny", "JobService/DenyGate"]]) {
  test(`${button} on a page that is old names the run that the page shows, and says why it was refused`, async () => {
    const { api, movesOn } = server();
    await open();
    movesOn();
    await setValue(reason(), "Read it twice");
    await click(buttonNamed(button, query("[data-gate]")));

    expect(api.writes()).toStrictEqual([[call, { jobId: "j_1", reason: "Read it twice", runId: "run_1" }]]);
    expect(query('[role="alert"]').textContent).toMatch(/ran again since you read this gate/);
    expect(readable("Read it twice"), "a refused decision keeps the reason on the page").toBe(true);
  });

  test(`the refusal of ${button} stays on the page when the page shows the next gate, and the next decision names its run`, async () => {
    const { api, movesOn } = server();
    await open();
    await soon(() => expect(api.streams(JobService.method.watchJob)).toHaveLength(1));
    movesOn();
    await click(buttonNamed(button, query("[data-gate]")));
    api.streams(JobService.method.watchJob)[0].push({ seq: 2n, event: { seq: 2n, type: "run.ended" } });
    await soon(() => expect(step()).toBe("approve-prod"));
    expect(document.querySelector('[role="alert"]')?.textContent, "the person still sees why their decision did not count").toMatch(/ran again since you read this gate/);

    await thePause();
    await click(buttonNamed(button, query("[data-gate]")));
    expect(api.writes()).toStrictEqual([[call, { jobId: "j_1", runId: "run_1" }], [call, { jobId: "j_1", runId: "run_2" }]]);
    await soon(() => expect(document.querySelector('[role="alert"]'), "the decision counted, so the refusal goes away").toBe(null));
  });
}

test("Send back names the run of the gate while the change still loads", async () => {
  const { api } = server();
  const slow = deferred<GetGateChangeResponse>();
  api.on(JobService.method.getGateChange, () => slow.promise);
  await open();
  await setValue(reason(), "Shorter");
  await click(buttonNamed("Send back", query("[data-gate]")));
  expect(api.calls(JobService.method.sendBackGate).map(call => call.wire)).toStrictEqual([{ jobId: "j_1", message: "Shorter", runId: "run_1" }]);
});

const openAtTheSpec = async () => {
  await open();
  await soon(() => expect(commits()).toContain("Write the spec"));
};

test("a page that goes from one gate directly to the next shows the change of the next gate, and Approve names its run", async () => {
  const { api, shows } = server();
  await openAtTheSpec();
  await shows(production);
  await soon(() => expect(commits()).toContain("Build the toasts"));
  expect(commits()).not.toContain("Write the spec");
  await thePause();
  await click(buttonNamed("Approve", query("[data-gate]")));
  expect(api.writes()).toStrictEqual([["JobService/ApproveGate", { jobId: "j_1", runId: "run_2" }]]);
});

test("while the change of the next gate loads, the change of the gate before it does not show", async () => {
  const { api, shows } = server();
  await openAtTheSpec();
  const slow = deferred<ReturnType<typeof changeOf>>();
  api.on(JobService.method.getGateChange, () => slow.promise);
  await shows(production);
  expect(commits()).toBe("");
  slow.resolve(changeOf("run_2"));
  await soon(() => expect(commits()).toContain("Build the toasts"));
});

test("Send back works at a gate that the page reached directly from the gate before it", async () => {
  const { api, shows } = server();
  await openAtTheSpec();
  await shows(production);
  await setValue(reason(), "Fewer colors");
  await thePause();
  await click(buttonNamed("Send back", query("[data-gate]")));
  expect(api.writes()).toStrictEqual([["JobService/SendBackGate", { jobId: "j_1", message: "Fewer colors", runId: "run_2" }]]);
  expect(alert()).toBe(undefined);
});

test("a comment on the change of one gate does not go along to the next gate", async () => {
  const { shows } = server();
  await openAtTheSpec();
  await click(query('button[aria-label="Comment on line 1"]'));
  await setValue(query<HTMLTextAreaElement>('textarea[aria-label="Comment on line 1"]'), "Say why.");
  expect(query("[data-send-back-hint]").textContent).toMatch(/takes your comment to spec/);
  await shows(production);
  expect(query("[data-send-back-hint]").textContent).toMatch(/needs a reason or a comment/);
});

test("after a refusal the page shows the change of the gate where the job waits, and an approval of it counts", async () => {
  const { api, movesOn, tells } = server();
  await openAtTheSpec();
  movesOn();
  await click(buttonNamed("Approve", query("[data-gate]")));
  expect(alert()).toMatch(/read the gate again/);
  await tells();
  await soon(() => expect(commits()).toContain("Build the toasts"));
  expect(commits()).not.toContain("Write the spec");
  await thePause();
  await click(buttonNamed("Approve", query("[data-gate]")));
  expect(api.writes().map(([, wire]) => wire.runId)).toStrictEqual(["run_1", "run_2"]);
  await soon(() => expect(alert()).toBe(undefined));
});

test("the change of the next gate never shows under the question of the gate before it", async () => {
  const { api, movesOn, tells } = server();
  const change = deferred<ReturnType<typeof changeOf>>();
  api.on(JobService.method.getGateChange, () => change.promise);
  await open();
  expect(step()).toBe("approve-spec");
  movesOn();
  change.resolve(changeOf("run_2"));
  await pass(50);
  expect(step() === "approve-spec" && commits().includes("Build the toasts"), "the page asks about the spec and shows the change for production").toBe(false);
  await tells();
  await soon(() => expect(commits()).toContain("Build the toasts"));
});

for (const [button, call] of [["Approve", "JobService/ApproveGate"], ["Deny", "JobService/DenyGate"]]) {
  test(`at a gate that names no run, the page shows the change that the server gives, and ${button} names no run`, async () => {
    const { api, movesTo } = server();
    movesTo({ ...spec, runId: undefined });
    api.on(JobService.method.getGateChange, () => changeOf("run_1"));
    await openAtTheSpec();
    await click(buttonNamed(button, query("[data-gate]")));
    expect(api.writes()).toStrictEqual([[call, { jobId: "j_1" }]]);
    expect(alert()).toBe(undefined);
  });
}

test("the reason of a refused decision is still on the page when it shows the next gate", async () => {
  const { movesOn, tells } = server();
  await open();
  movesOn();
  await setValue(reason(), "Read it twice");
  await click(buttonNamed("Approve", query("[data-gate]")));
  await tells();
  expect(readable("Read it twice")).toBe(true);
});

test("a refusal because the job does not wait does not show at a later gate", async () => {
  const { movesTo, tells, shows } = server();
  await open();
  movesTo(undefined);
  await setValue(reason(), "Read it twice");
  await click(buttonNamed("Approve", query("[data-gate]")));
  await tells();
  await shows(production);
  expect(alert()).toBe(undefined);
  expect(readable("Read it twice")).toBe(false);
});

test("a refusal because the job ran again shows at the next gate, and not at a gate after more work", async () => {
  const { movesOn, tells, shows } = server();
  await open();
  movesOn();
  await setValue(reason(), "Read it twice");
  await click(buttonNamed("Approve", query("[data-gate]")));
  await tells();
  expect(alert()).toMatch(/ran again since you read this gate/);
  await shows(undefined);
  await shows(release);
  expect(alert()).toBe(undefined);
  expect(readable("Read it twice")).toBe(false);
});

for (const button of ["Approve", "Deny", "Send back"]) {
  test(`with no live updates, a refused ${button} brings the page to the gate where the job waits`, async () => {
    const { api, movesOn } = server();
    api.refuse(JobService.method.watchJob, () => connectFailure("unavailable", "the stream is down"));
    await openAtTheSpec();
    movesOn();
    await setValue(reason(), "Read it twice");
    await click(buttonNamed(button, query("[data-gate]")));
    await soon(() => expect(step()).toBe("approve-prod"));
    await soon(() => expect(commits()).toContain("Build the toasts"));
    expect(alert(), "the person still sees why their decision did not count").toMatch(/ran again since you read this gate/);
  });
}

test("with no live updates, a decision on a gate that somebody else decided takes the gate off the page", async () => {
  const { api, movesTo } = server();
  api.refuse(JobService.method.watchJob, () => connectFailure("unavailable", "the stream is down"));
  await open();
  movesTo(undefined);
  await click(buttonNamed("Approve", query("[data-gate]")));
  await soon(() => expect(document.querySelector("[data-gate]")).toBe(null));
});

test("with no live updates, a change of a later run brings the page to the gate where the job waits", async () => {
  const { api, movesOn } = server();
  api.refuse(JobService.method.watchJob, () => connectFailure("unavailable", "the stream is down"));
  const change = deferred<ReturnType<typeof changeOf>>();
  api.on(JobService.method.getGateChange, () => change.promise);
  await open();
  expect(step()).toBe("approve-spec");
  movesOn();
  change.resolve(changeOf("run_2"));
  await soon(() => expect(step()).toBe("approve-prod"));
  await soon(() => expect(commits()).toContain("Build the toasts"));
});

test("a server that keeps giving the change of another run is not asked again and again", async () => {
  const { api } = server();
  api.on(JobService.method.getGateChange, () => changeOf("run_2"));
  await open();
  await pass(100);
  expect(api.calls(JobService.method.getGateChange)).toHaveLength(2);
  expect(commits()).toBe("");
});

test("a decision that fails for a lost connection reads the job again and keeps its reason at the next gate", async () => {
  const { api, movesOn } = server();
  api.refuse(JobService.method.watchJob, () => connectFailure("unavailable", "the stream is down"));
  api.on(JobService.method.approveGate, () => connectFailure("unavailable", "the connection is lost"));
  await open();
  movesOn();
  await setValue(reason(), "Read it twice");
  await click(buttonNamed("Approve", query("[data-gate]")));
  await soon(() => expect(step()).toBe("approve-prod"));
  expect(alert()).toMatch(/connection is lost/);
  expect(reason().value).toBe("Read it twice");
});

test("only the reason of a refused decision goes along to the next gate", async () => {
  const { movesOn, tells, shows } = server();
  await open();
  movesOn();
  await setValue(reason(), "Read it twice");
  await click(buttonNamed("Approve", query("[data-gate]")));
  await tells();
  expect(reason().value).toBe("Read it twice");
  await setValue(reason(), "Not on a Friday");
  await shows(release);
  expect(reason().value).toBe("");
});

const panel = () => query("[data-gate]");
const decided = (api: ReturnType<typeof server>["api"]) => [...new Set(api.writes().map(([, wire]) => wire.runId))];
const streamDown = (api: ReturnType<typeof server>["api"]) => api.refuse(JobService.method.watchJob, () => connectFailure("unavailable", "the stream is down"));
const deciding = ["Approve", "Deny", "Send back"];

for (const button of deciding) {
  test(`${button} counts at a gate that replaced another one only after a pause`, async () => {
    const { api, movesOn } = server();
    streamDown(api);
    await openAtTheSpec();
    movesOn();
    await setValue(reason(), "Read it twice");
    await click(buttonNamed(button, panel()));
    await soon(() => expect(step()).toBe("approve-prod"));
    await click(buttonNamed(button, panel()));
    await pass(400);
    await click(buttonNamed(button, panel()));
    expect(decided(api)).toStrictEqual(["run_1"]);

    await thePause();
    await click(buttonNamed(button, panel()));
    expect(decided(api)).toStrictEqual(["run_1", "run_2"]);
  });

  test(`${button} counts only after a pause when a live update brings the next gate`, async () => {
    const { api, shows } = server();
    await openAtTheSpec();
    await shows(production);
    await setValue(reason(), "Read it twice");
    await click(buttonNamed(button, panel()));
    await pass(400);
    await click(buttonNamed(button, panel()));
    expect(api.writes()).toStrictEqual([]);

    await thePause();
    await click(buttonNamed(button, panel()));
    expect(decided(api)).toStrictEqual(["run_2"]);
  });

  test(`${button} says that it is off during the pause, and takes the focus after it`, async () => {
    const { shows } = server();
    await openAtTheSpec();
    await shows(production);
    await setValue(reason(), "Read it twice");
    expect(isOff(buttonNamed(button, panel()))).toBe(true);

    await thePause();
    expect(isOff(buttonNamed(button, panel()))).toBe(false);
    await focus(buttonNamed(button, panel()));
    expect(active()).toBe(buttonNamed(button, panel()));
  });
}

test("each new gate has a pause of its own", async () => {
  const { api, shows } = server();
  await openAtTheSpec();
  await shows(production);
  await pass(700);
  await shows(release);
  await pass(400);
  await click(buttonNamed("Approve", panel()));
  expect(api.writes()).toStrictEqual([]);
  await thePause();
  await click(buttonNamed("Approve", panel()));
  expect(decided(api)).toStrictEqual(["run_3"]);
});

test("a gate that a person opens has no pause, and a new read of it brings none", async () => {
  const { api, shows } = server();
  await open();
  expect(isOff(buttonNamed("Approve", panel()))).toBe(false);
  await shows(spec);
  await pass(200);
  expect(api.calls(JobService.method.getJob).length).toBeGreaterThan(1);
  expect(isOff(buttonNamed("Approve", panel()))).toBe(false);
  await click(buttonNamed("Approve", panel()));
  expect(decided(api)).toStrictEqual(["run_1"]);
});

test("a gate that the page shows after more work of the job has no pause", async () => {
  const { api, shows } = server();
  await openAtTheSpec();
  await shows(undefined);
  await shows(production);
  expect(isOff(buttonNamed("Approve", panel()))).toBe(false);
  await click(buttonNamed("Approve", panel()));
  expect(decided(api)).toStrictEqual(["run_2"]);
});

const inPanel: Record<string, () => HTMLElement> = { "Approve": () => buttonNamed("Approve", panel()), "the reason": reason };
for (const [name, field] of Object.entries(inPanel)) {
  test(`the focus on ${name} stays in the panel when the next gate comes, and on no button that decides`, async () => {
    const { shows } = server();
    await openAtTheSpec();
    await focus(field());
    await shows(production);
    expect(query("[data-decisions]").contains(active()), "a person with a keyboard does not start again at the top of the page").toBe(true);
    expect(deciding.map(button => buttonNamed(button, panel()))).not.toContain(active());
    await thePause();
    expect(query("[data-decisions]").contains(active()), "the end of the pause keeps it there").toBe(true);
  });
}

test("the next gate does not take the focus from another part of the page", async () => {
  const { shows } = server();
  await openAtTheSpec();
  const reply = query<HTMLTextAreaElement>('textarea[placeholder="Tell the next run what to change"]');
  await focus(reply);
  await shows(production);
  await thePause();
  expect(active()).toBe(reply);
});

test("a person can write during the pause, and its end keeps the text and the focus", async () => {
  const { shows } = server();
  await openAtTheSpec();
  await shows(production);
  await soon(() => expect(commits()).toContain("Build the toasts"));
  expect(reason().disabled || reason().readOnly).toBe(false);
  await click(query('button[aria-label="Comment on line 1"]'));
  await setValue(query<HTMLTextAreaElement>('textarea[aria-label="Comment on line 1"]'), "Say why.");
  await focus(reason());
  await setValue(reason(), "Read it twice");
  await thePause();
  expect(reason().value).toBe("Read it twice");
  expect(active()).toBe(reason());
  expect(query<HTMLTextAreaElement>('textarea[aria-label="Comment on line 1"]').value).toBe("Say why.");
});

test("a refusal and its reason go away when the page shows one more gate", async () => {
  const { movesOn, tells, shows } = server();
  await open();
  movesOn();
  await setValue(reason(), "Read it twice");
  await click(buttonNamed("Approve", panel()));
  await tells();
  expect(alert()).toMatch(/ran again since you read this gate/);
  await shows(release);
  expect(alert()).toBe(undefined);
  expect(readable("Read it twice")).toBe(false);
});

test("a refusal shows at once, also while the job is still being read again", async () => {
  const { api, movesOn } = server();
  streamDown(api);
  await openAtTheSpec();
  movesOn();
  const slow = deferred<ReturnType<typeof answerFor>>();
  api.on(JobService.method.getJob, () => slow.promise);
  await click(buttonNamed("Approve", panel()));
  await soon(() => expect(queryAll('[role="alert"]').map(shown => shown.textContent).join()).toMatch(/ran again since you read this gate/));
  expect(buttonNamed("Approve", panel()).getAttribute("aria-busy")).toBe(null);
  slow.resolve(answerFor(production));
  await soon(() => expect(step()).toBe("approve-prod"));
});

test("a person can ask again for the change when the server gives only that of another run", async () => {
  const { api } = server();
  api.on(JobService.method.getGateChange, () => changeOf("run_2"));
  await open();
  await soon(() => buttonNamed("Retry", panel()));
  expect(commits()).toBe("");
  api.on(JobService.method.getGateChange, () => changeOf("run_1"));
  await click(buttonNamed("Retry", panel()));
  await soon(() => expect(commits()).toContain("Write the spec"));
  expect(alert()).toBe(undefined);
});
