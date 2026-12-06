// What a run's events show as the run goes on, against a control plane that
// pages them the way the real one does: 128 to a page, and an empty page that
// answers with the cursor it was asked from.
import { expect, onTestFinished, test, vi } from "vitest";
import React, { act } from "react";
import { useRunsEvents } from "@/job/use-runs-events";
import { useLiveJob } from "@/live";
import type { Run } from "@/gen/jidoka/v1/jobs_pb";
import { mockApi } from "./test-api";
import { eventually, query, render } from "./test-dom";
import { JobService, RunService, RunState, processOutput, run, runEvents, type RunEvent } from "./test-fixtures";

const pageSize = 128;
const started = new Date().toISOString();
const live = run({ id: "run_1", state: RunState.RUNNING, startedAt: started });
const ended = run({ id: "run_1", state: RunState.SUCCEEDED, startedAt: started, endedAt: started });

// A run's log on the control plane, which a test grows as the run goes on.
function log() {
  const sent: RunEvent[] = [];
  return {
    send: (count: number) => { for (let index = 0; index < count; index++) sent.push(processOutput(`line ${sent.length + 1}\n`)); },
    // The page after a cursor: up to 128 events, and the cursor of the last
    // one, or the cursor asked from when there are none.
    after: (cursor: bigint) => {
      const events = sent.slice(Number(cursor), Number(cursor) + pageSize);
      return runEvents({ events, nextCursor: cursor + BigInt(events.length) });
    },
  };
}

function Probe({ runs }: { runs: Run[] }) {
  useLiveJob("j_1");
  const { eventsByRun } = useRunsEvents(runs);
  return React.createElement("p", { "data-count": "" }, String(eventsByRun.run_1?.length ?? 0));
}

const shown = () => Number(query("[data-count]").textContent);

// A live run with its first events shown, and the job's stream open. The run
// says it sent more through that stream, and nothing else makes the page ask.
async function watch(first: number) {
  vi.useFakeTimers({ toFake: ["setInterval", "clearInterval"] });
  onTestFinished(() => { vi.useRealTimers(); });
  const server = log();
  server.send(first);
  const api = mockApi().on(RunService.method.listRunEvents, ({ afterCursor }) => server.after(afterCursor));
  await render(React.createElement(Probe, { runs: [live] }));
  await eventually(() => expect(shown()).toBe(first));
  await eventually(() => expect(api.streams(JobService.method.watchJob)).toHaveLength(1));
  const asked = () => api.calls(RunService.method.listRunEvents).map(call => Number(call.request.afterCursor));
  return {
    server,
    asked,
    // notice has the stream say the run sent output, and waits for the page to ask again.
    notice: async () => {
      const before = asked().length;
      api.streams(JobService.method.watchJob)[0].push({ seq: 1n, runId: "run_1" });
      await eventually(() => expect(asked().length).toBeGreaterThan(before));
    },
    quiet: () => act(async () => { await vi.advanceTimersByTimeAsync(10 * 60_000); }),
  };
}

test("a notice that finds a full page of new events shows them all", async () => {
  const { server, asked, notice } = await watch(3);
  server.send(pageSize);
  await notice();
  await eventually(() => expect(shown()).toBe(3 + pageSize));
  expect(asked(), "it asks after the last event, then after the full page, which is empty").toStrictEqual([0, 3, 131]);

  server.send(5);
  await notice();
  await eventually(() => expect(shown(), "the next notice adds to them").toBe(3 + pageSize + 5));
});

test("a notice that finds two full pages of new events shows them all", async () => {
  const { server, asked, notice } = await watch(3);
  server.send(2 * pageSize);
  await notice();
  await eventually(() => expect(shown()).toBe(3 + 2 * pageSize));
  expect(asked()).toStrictEqual([0, 3, 131, 259]);
});

test("a notice that finds nothing new keeps what is shown and asks after the last event", async () => {
  const { server, asked, notice } = await watch(pageSize);
  await notice();
  await notice();
  expect(shown()).toBe(pageSize);
  expect(asked().slice(-2), "again from where it left off, not from the start").toStrictEqual([pageSize, pageSize]);
  server.send(1);
  await notice();
  await eventually(() => expect(shown()).toBe(pageSize + 1));
});

test("a live run's events are not asked for again until the job's stream names the run", async () => {
  const { server, asked, quiet } = await watch(3);
  server.send(10);
  await quiet();
  expect(asked(), "no timer asks, however long the run goes quiet").toStrictEqual([0]);
  expect(shown()).toBe(3);
});
