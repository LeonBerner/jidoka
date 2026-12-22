export const words = { done: "Done", stopped: "Failed", attention: "Held", queued: "Not reached" };

/** What can happen to the job. `at` names the step that stops it, and no step stops a job that merges. */
export const outcomes = {
  pass: {
    label: "Everything passes",
    state: "done",
    result: "Merged",
    text: "The change is low risk, its checks passed and auto-merge is on.",
  },
  fail: {
    label: "A check fails",
    at: "check",
    state: "stopped",
    result: "Failed",
    text: "The agent’s fix failed too, so Jidoka pushes nothing.",
  },
  risk: {
    label: "The change is risky",
    at: "merge",
    state: "attention",
    result: "Needs a person",
    text: "The change is high risk, so its pull request stays open for a person.",
  },
};

export const opensOn = "fail";

export function lampStates(names, { at, state }) {
  const stop = at === undefined ? names.length : names.indexOf(at);
  if (stop === -1) throw new Error(`the job stops at ${at}, which is not a step of the default pipeline`);
  return names.map((_, index) => (index < stop ? "done" : index === stop ? state : "queued"));
}
