import type { Runner } from "@/gen/jidoka/v1/runners_pb";

export type RunnerState = "busy" | "online" | "offline";

export function runnerState(runner: Runner): RunnerState {
  if (!runner.online) return "offline";
  return heldBy(runner) ? "busy" : "online";
}

export function heldBy(runner: Runner) {
  return runner.jobs.length + runner.hiddenJobs;
}

export function onlineHarnessSet(runners: Pick<Runner, "online" | "harnesses">[] = []): Set<string> {
  const set = new Set<string>();
  for (const runner of runners) {
    if (!runner.online) continue;
    for (const name of runner.harnesses) {
      if (name !== "steps") set.add(name);
    }
  }
  return set;
}
