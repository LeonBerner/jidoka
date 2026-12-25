import { expect, test } from "vitest";
import React from "react";
import { JobPage, JobView } from "./page";
import { repliesByRun } from "./runs";
import { connectFailure, mockApi } from "@/testing/api";
import { click, eventually, press, query, queryAll, render, setValue } from "@/testing/dom";
import { HistoryKind, JobService, JobState, RunService, RunState, UserRole, getJob, historyEntry, job, run, runEvents } from "@/testing/fixtures";

const now = new Date().toISOString();
const reply = (id: number, body: string, consumedByRun = "", author = "alice") => historyEntry({ id: BigInt(id), kind: HistoryKind.COMMENT, author, body, consumedByRun, createdAt: now });
const request = historyEntry({ id: 1n, kind: HistoryKind.REQUEST, author: "alice", body: "Rename the helper", consumedByRun: "run_1", createdAt: now });
const running = (history = [request]) => getJob({
  job: job({ id: "j_1", title: "Rename the helper", repository: "owner/repo", pipeline: "default", state: JobState.RUNNING, createdAt: now, updatedAt: now }),
  history,
  runs: [run({ id: "run_1", state: RunState.RUNNING, startedAt: now })],
});

const box = () => query<HTMLTextAreaElement>("[data-reply] textarea");
const send = () => query<HTMLButtonElement>("[data-reply] button[type=submit]");
const repliesOf = (scope: string) => queryAll(`${scope} [data-replies] li`).map(item => item.textContent);

test("a reply to a running job is sent from under the run's output, and says it waits for the run to end", async () => {
  let refuse = false;
  const api = mockApi()
    .on(RunService.method.listRunEvents, () => runEvents({ events: [] }))
    .on(JobService.method.getJob, () => running())
    .on(JobService.method.replyJob, () => refuse ? connectFailure("failed_precondition", "the job is still running") : {});
  await render(React.createElement(JobPage, { jobID: "j_1", role: UserRole.MEMBER }));
  await eventually(() => query("[data-reply]"));

  const page = query("[data-step-column]");
  expect(page.innerHTML.indexOf("data-step-panel") < page.innerHTML.indexOf("data-reply"), "the box is under the run's output").toBeTruthy();
  expect(box().placeholder).toBe("Tell the next run what to change");
  expect(query("[data-reply-hint]").textContent).toBe("Your reply waits for this run to end, and the next run reads it");
  expect(send().disabled, "an empty reply cannot be sent").toBe(true);

  await setValue(box(), "  Keep the old name as an alias.\n");
  await click(send());
  expect(api.calls(JobService.method.replyJob).map(call => [call.http, call.wire])).toStrictEqual([["POST", { jobId: "j_1", message: "Keep the old name as an alias." }]]);
  await eventually(() => expect(box().value, "the box empties once the reply is sent").toBe(""));
  expect(query('[data-reply] [role="status"]').textContent, "a screen reader is told").toBe("Reply sent");
  expect(api.calls(JobService.method.getJob).length, "the job is read again").toBeGreaterThan(1);

  refuse = true;
  await setValue(box(), "And the tests.");
  await press(box(), "Enter", { ctrlKey: true });
  expect(api.calls(JobService.method.replyJob)).toHaveLength(2);
  await eventually(() => expect(query('[data-reply] [role="alert"]').textContent).toBe("The job is still running."));
  expect(box().value, "a refused reply stays in the box").toBe("And the tests.");

  await setValue(box(), "x".repeat(4097));
  expect(send().disabled).toBe(true);
  expect(query('[data-reply] [role="alert"]').textContent).toBe("A reply is at most 4096 bytes");
});

test("a reply says what becomes of it in each state, and only those who may run jobs reply", async () => {
  const hint = (state: JobState, role = UserRole.MEMBER, source = "") => {
    const view = running();
    view.job!.state = state;
    view.job!.source = source;
    return render(React.createElement(JobView, { detail: view, role })).then(() => document.querySelector("[data-reply-hint]")?.textContent ?? null);
  };
  expect(await hint(JobState.QUEUED)).toBe("The queued run reads your reply when it starts");
  expect(await hint(JobState.WAITING)).toBe("Your reply waits for the gate, and the run after it reads it");
  expect(await hint(JobState.FAILED)).toBe("Replying runs the job again on its branch");
  expect(await hint(JobState.RUNNING, UserRole.VIEWER), "a viewer cannot reply").toBe(null);
  expect(await hint(JobState.RUNNING, UserRole.MEMBER, "eval"), "an eval job takes no reply").toBe(null);
});

test("the runs column shows the replies a run started with, and those that wait for the next run", async () => {
  const history = [request, reply(2, "Keep the old name as an alias.", "run_2"), reply(3, "Rename the tests too.")];
  const twoRuns = running(history);
  twoRuns.runs = [run({ id: "run_1", state: RunState.SUCCEEDED, startedAt: now, endedAt: now }), run({ id: "run_2", state: RunState.RUNNING, startedAt: now })];
  await render(React.createElement(JobView, { detail: twoRuns }));
  expect(repliesOf('[data-run="2"]'), "the reply is why run 2 started").toStrictEqual(["alice Keep the old name as an alias."]);
  expect(query("[data-next-run] header").textContent).toBe("Next runAfter run 2");
  expect(repliesOf("[data-next-run]"), "a reply no run has read waits for the next").toStrictEqual(["alice Rename the tests too."]);

  const queued = running(history);
  queued.job!.state = JobState.QUEUED;
  queued.runs = [run({ id: "run_1", state: RunState.SUCCEEDED, startedAt: now, endedAt: now }), run({ id: "run_2", state: RunState.SUCCEEDED, startedAt: now, endedAt: now }), run({ id: "run_3", state: RunState.QUEUED })];
  await render(React.createElement(JobView, { detail: queued }));
  expect(repliesOf('[data-run="3"]'), "a queued run reads the reply when it starts").toStrictEqual(["alice Rename the tests too."]);
  expect(document.querySelector("[data-next-run]")).toBe(null);
});

test("repliesByRun groups what people said by the run that read it", () => {
  const said = repliesByRun([request, reply(2, "First", "run_2"), reply(3, "Second", "run_2"), reply(4, "Not read yet")]);
  expect([...said.keys()]).toStrictEqual(["run_2", ""]);
  expect(said.get("run_2")?.map(entry => entry.body)).toStrictEqual(["First", "Second"]);
  expect(said.get("")?.map(entry => entry.body)).toStrictEqual(["Not read yet"]);
});
