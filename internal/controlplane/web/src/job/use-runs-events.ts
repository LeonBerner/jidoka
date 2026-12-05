import { useEffect, useRef, useState } from "react";
import { Code, ConnectError } from "@connectrpc/connect";
import type { Run } from "@/gen/jidoka/v1/jobs_pb";
import type { RunEvent } from "@/gen/jidoka/v1/runs_pb";
import { describeError, runs as runsClient, SignedOutError } from "../client";
import { pollEvents } from "../step-log";

export const pollMillis = 2000;
const eventPage = 128;

// isAbort says a call ended because the caller aborted it.
export function isAbort(failure: unknown): boolean {
  return ConnectError.from(failure).code === Code.Canceled;
}

type RunEvents = { events: RunEvent[]; error: string; loaded: boolean };
type Poll = { live: boolean; stop: () => void };

// useRunsEvents reads events for every run in one logical execution, preserving
// already-loaded pre-gate logs when a continuation run starts and doing one
// final fetch when a live run finishes.
export function useRunsEvents(runs: Run[] = [], onSignedOut?: () => void) {
  const [byRun, setByRun] = useState<Record<string, RunEvents>>({});
  const polls = useRef(new Map<string, Poll>());
  const cursors = useRef(new Map<string, bigint>());
  const onSignedOutRef = useRef(onSignedOut);
  onSignedOutRef.current = onSignedOut;
  const runsKey = runs.map(run => `${run.id}:${pollEvents(run) ? 1 : 0}`).join("|");

  useEffect(() => {
    const active = new Map(runs.map(run => [run.id, pollEvents(run)]));
    for (const [id, entry] of polls.current.entries()) {
      if (!active.has(id) || entry.live !== active.get(id)) {
        entry.stop();
        polls.current.delete(id);
      }
      if (!active.has(id)) {
        cursors.current.delete(id);
      }
    }

    for (const run of runs) {
      if (polls.current.has(run.id)) continue;
      const runId = run.id;
      const live = pollEvents(run);
      let stopped = false;
      let cursor = cursors.current.get(runId) ?? 0n;
      let timer: number | undefined;
      const controller = new AbortController();
      polls.current.set(runId, {
        live,
        stop: () => { stopped = true; window.clearTimeout(timer); controller.abort(); },
      });

      const update = (change: (prior: RunEvents) => RunEvents) => setByRun(previous => ({
        ...previous,
        [runId]: change(previous[runId] || { events: [], error: "", loaded: false }),
      }));

      async function poll() {
        let retry = false;
        try {
          let more = true;
          while (more && !stopped) {
            const page = await runsClient.listRunEvents({ runId, afterCursor: cursor }, { signal: controller.signal });
            if (stopped) return;
            cursor = page.nextCursor;
            cursors.current.set(runId, cursor);
            update(prior => ({ events: [...prior.events, ...page.events], error: "", loaded: true }));
            more = page.events.length === eventPage;
          }
        } catch (failure) {
          if (stopped || isAbort(failure)) return;
          if (failure instanceof SignedOutError) {
            onSignedOutRef.current?.();
            return;
          }
          retry = true;
          update(prior => ({ ...prior, error: describeError(failure) }));
        }
        if (!stopped && (retry || live)) timer = window.setTimeout(poll, pollMillis);
      }
      poll();
    }
  }, [runsKey]);

  useEffect(() => () => {
    for (const entry of polls.current.values()) entry.stop();
    polls.current.clear();
  }, []);

  const eventsByRun: Record<string, RunEvent[]> = {};
  let error = "";
  let loaded = runs.length > 0;
  for (const run of runs) {
    const snap = byRun[run.id];
    eventsByRun[run.id] = snap?.events || [];
    if (snap?.error) error = snap.error;
    if (!snap?.loaded) loaded = false;
  }
  return { eventsByRun, error, loaded };
}
