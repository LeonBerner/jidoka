import { useEffect, useRef, useState } from "react";
import { api, SignedOutError } from "../api.js";
import { pollEvents } from "../step-log.js";

export const pollMillis = 2000;
const eventPage = 128;

// useRunsEvents reads events for every run in one logical execution, preserving
// already-loaded pre-gate logs when a continuation run starts and doing one
// final fetch when a live run finishes.
export function useRunsEvents(runs = [], onSignedOut) {
  const [byRun, setByRun] = useState({});
  const stateRef = useRef(new Map());
  const cursorsRef = useRef(new Map());
  const onSignedOutRef = useRef(onSignedOut);
  onSignedOutRef.current = onSignedOut;
  const runsKey = runs.map(run => `${run.id}:${pollEvents(run) ? 1 : 0}`).join("|");

  useEffect(() => {
    const active = new Map(runs.map(run => [run.id, pollEvents(run)]));
    for (const [id, entry] of stateRef.current.entries()) {
      if (!active.has(id) || entry.live !== active.get(id)) {
        entry.stop();
        stateRef.current.delete(id);
      }
      if (!active.has(id)) {
        cursorsRef.current.delete(id);
      }
    }

    for (const run of runs) {
      if (stateRef.current.has(run.id)) continue;
      const runID = run.id;
      const live = pollEvents(run);
      let stopped = false;
      let cursor = cursorsRef.current.get(runID) || 0;
      let timer;
      const controller = new AbortController();
      const entry = {
        live,
        stop: () => { stopped = true; window.clearTimeout(timer); controller.abort(); },
      };
      stateRef.current.set(runID, entry);

      async function poll() {
        let retry = false;
        try {
          let more = true;
          while (more && !stopped) {
            const page = await api(`/api/v1/runs/${encodeURIComponent(runID)}/events?after=${cursor}`, { signal: controller.signal });
            if (stopped) return;
            cursor = page.cursor;
            cursorsRef.current.set(runID, cursor);
            setByRun(previous => {
              const prior = previous[runID] || { events: [], error: "", loaded: false };
              return {
                ...previous,
                [runID]: { events: [...prior.events, ...page.events], error: "", loaded: true },
              };
            });
            more = page.events.length === eventPage;
          }
        } catch (failure) {
          if (stopped || failure?.name === "AbortError") return;
          if (failure instanceof SignedOutError) {
            onSignedOutRef.current?.();
            return;
          }
          retry = true;
          setByRun(previous => {
            const prior = previous[runID] || { events: [], error: "", loaded: false };
            return { ...previous, [runID]: { ...prior, error: failure.message } };
          });
        }
        if (!stopped && (retry || live)) timer = window.setTimeout(poll, pollMillis);
      }
      poll();
    }
  }, [runsKey]);

  useEffect(() => () => {
    for (const entry of stateRef.current.values()) entry.stop();
    stateRef.current.clear();
  }, []);

  const eventsByRun = {};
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
