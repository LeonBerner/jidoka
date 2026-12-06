// What a run's events show as the run goes on, against a control plane that
// pages them the way the real one does: 128 to a page, and an empty page that
// answers with the cursor it was asked from.
import { expect, onTestFinished, test, vi } from "vitest";
import React, { act } from "react";
import { useRunsEvents } from "@/job/use-runs-events";
import type { Run } from "@/gen/jidoka/v1/jobs_pb";
import { mockApi } from "./test-api";
import { eventually, query, render } from "./test-dom";
import { RunService, RunState, processOutput, run, runEvents, type RunEvent } from "./test-fixtures";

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
  const { eventsByRun } = useRunsEvents(runs);
  return React.createElement("p", { "data-count": "" }, String(eventsByRun.run_1?.length ?? 0));
}

const shown = () => Number(query("[data-count]").textContent);

// A live run with its first events shown, and its poll held until the test
// passes the time.
async function watch(first: number) {
  vi.useFakeTimers({ toFake: ["setInterval", "clearInterval"] });
  onTestFinished(() => { vi.useRealTimers(); });
  const server = log();
  server.send(first);
  const api = mockApi().on(RunService.method.listRunEvents, ({ afterCursor }) => server.after(afterCursor));
  await render(React.createElement(Probe, { runs: [live] }));
  await eventually(() => expect(shown()).toBe(first));
  return {
    server,
    asked: () => api.calls(RunService.method.listRunEvents).map(call => Number(call.request.afterCursor)),
    poll: () => act(async () => { await vi.advanceTimersByTimeAsync(2000); }),
  };
}

test("a poll that finds a full page of new events shows them all", async () => {
  const { server, asked, poll } = await watch(3);
  server.send(pageSize);
  await poll();
  await eventually(() => expect(shown()).toBe(3 + pageSize));
  expect(asked(), "the poll asks after the last event, then after the full page, which is empty").toStrictEqual([0, 3, 131]);

  server.send(5);
  await poll();
  await eventually(() => expect(shown(), "the next poll adds to them").toBe(3 + pageSize + 5));
});

test("a poll that finds two full pages of new events shows them all", async () => {
  const { server, asked, poll } = await watch(3);
  server.send(2 * pageSize);
  await poll();
  await eventually(() => expect(shown()).toBe(3 + 2 * pageSize));
  expect(asked()).toStrictEqual([0, 3, 131, 259]);
});

test("a poll that finds nothing new keeps what is shown and asks after the last event", async () => {
  const { server, asked, poll } = await watch(pageSize);
  await poll();
  await poll();
  expect(shown()).toBe(pageSize);
  expect(asked().slice(-2), "again from where it left off, not from the start").toStrictEqual([pageSize, pageSize]);
  server.send(1);
  await poll();
  await eventually(() => expect(shown()).toBe(pageSize + 1));
});

test("the read when a run ends shows the events it sent last, even a full page of them", async () => {
  const { server, asked } = await watch(3);
  server.send(pageSize);
  await render(React.createElement(Probe, { runs: [ended] }));
  await eventually(() => expect(shown()).toBe(3 + pageSize));
  expect(asked(), "one more read, after the last event").toStrictEqual([0, 3, 131]);
});
