// Every answer depends only on the time in the story, in seconds.
import { loadScenario, now, respond } from "../fixtures.js";

export const jobId = "j_7c2e41";

const pullRequest = "https://github.com/acme/api/pull/2063";
const headSha = "5d0c7e1b94a2f6380c1d7e5a9b3f42806ce1d7f3";
const agent = (name, model) => [{ name, options: { harness: "claude", model } }];
const planned = [
  { name: "checkout" },
  { name: "implement", agents: agent("implement", "opus") },
  { name: "check" },
  { name: "approve-change" },
  { name: "publish", agents: agent("publish", "sonnet") },
  { name: "merge-gate", agents: agent("merge-gate", "haiku") },
  { name: "merge" },
];

const clone = { name: "checkout", seconds: 7, output: [[2, "Cloning acme/api into the workspace"], [5, "Cloned acme/api at 1c7aa90 (main)"]] };
const firstRun = [
  clone,
  {
    name: "implement",
    seconds: 498,
    spend: { tokens: "201700", costUsd: 1.62 },
    output: [
      [10, "Claude Code started"],
      [45, "▸ Read internal/webhooks/handler.go"],
      [110, "▸ Read internal/store/webhooks.go"],
      [180, "▸ Search for ErrNotFound"],
      [260, "▸ Edit internal/webhooks/handler.go"],
      [340, "▸ Run go test ./internal/webhooks/..."],
      [415, "An unknown webhook ID now returns 404 instead of 500."],
      [470, "Finished after 14 turns in 8m 10s, $1.62"],
    ],
  },
  { name: "check", seconds: 41, output: [[3, "go vet ./..."], [15, "go test ./..."], [38, "2 checks passed"]] },
];
const secondRun = [
  clone,
  {
    name: "publish",
    seconds: 36,
    spend: { tokens: "17900", costUsd: 0.05 },
    output: [[3, "▸ Push the branch"], [12, "▸ Run gh pr create"], [28, `Opened ${pullRequest}`]],
  },
];
const mergeGateRun = [
  clone,
  {
    name: "merge-gate",
    seconds: 34,
    spend: { tokens: "12800", costUsd: 0.03 },
    output: [
      [4, "▸ Read .jidoka/merge-policy.md"],
      [12, "▸ Read the changed files"],
      [24, "The change is small and reverts cleanly. Risk: low."],
      [30, "Merge gate: approve (low risk) for #2063"],
    ],
  },
  { name: "merge", seconds: 2, output: [[1, "Handed #2063 to the control plane. It merges once every check passes."]] },
];

const lengthOf = (steps) => steps.reduce((total, step) => total + step.seconds, 0);
const runStart = 4;
export const gateAt = runStart + lengthOf(firstRun);
const checksSeconds = 90;

export function afterApproval(approvedAt) {
  const resumed = approvedAt + 2;
  const judged = resumed + lengthOf(secondRun) + 2;
  const handedOver = judged + lengthOf(mergeGateRun);
  return { resumed, judged, handedOver, merged: handedOver + checksSeconds };
}

const at = (seconds) => new Date(Date.parse(now) + seconds * 1000).toISOString();

function runAt(time, { id, start, steps, gate, ...facts }) {
  const end = start + lengthOf(steps);
  const ended = time >= end;
  const events = [];
  let begin = start;
  for (const step of steps) {
    events.push({ time: begin, type: "step.started", message: `name=${step.name}` });
    for (const [after, line] of step.output) {
      events.push({ time: begin + after, type: "process.output", stream: "stdout", data: Buffer.from(`${line}\n`).toString("base64") });
    }
    begin += step.seconds;
  }
  const results = steps.map(({ name, seconds, spend }) => ({
    name,
    kind: "STEP_KIND_COMMAND",
    state: "STEP_STATE_SUCCEEDED",
    duration: `${seconds}s`,
    ...spend,
    agents: planned.find((step) => step.name === name).agents,
  }));
  if (gate) results.push({ name: gate, kind: "STEP_KIND_GATE", state: "STEP_STATE_WAITING" });
  return {
    run: {
      id,
      state: !ended ? "RUN_STATE_RUNNING" : gate ? "RUN_STATE_WAITING" : "RUN_STATE_SUCCEEDED",
      harness: "steps",
      runner: "build-02",
      startedAt: at(start),
      ...facts,
      ...(ended && { endedAt: at(end), steps: results }),
    },
    events: events.filter((event) => event.time <= time).map((event, index) => ({ ...event, time: at(event.time), sequence: String(index + 1) })),
  };
}

function runsAt(time, approvedAt) {
  const { resumed, judged } = afterApproval(approvedAt);
  return [
    { id: "run_1", start: runStart, steps: firstRun, gate: "approve-change", hasCheckpoint: true },
    { id: "run_2", start: resumed, steps: secondRun, resumeFromStep: "publish" },
    { id: "run_3", start: judged, steps: mergeGateRun, headSha },
  ].filter((run) => time >= run.start).map((run) => runAt(time, run));
}

function jobAt(time, approvedAt) {
  const { judged, handedOver, merged } = afterApproval(approvedAt);
  const gated = time >= gateAt;
  const approved = time >= approvedAt;
  const state = time < runStart ? "QUEUED"
    : time >= merged ? "DONE"
    : time >= handedOver ? "PR_READY"
    : gated && !approved ? "WAITING"
    : "RUNNING";
  return {
    id: jobId,
    title: "Return 404 for unknown webhook IDs",
    state: `JOB_STATE_${state}`,
    repository: "acme/api",
    pipeline: "with-approval",
    source: "github",
    sourceUrl: "https://github.com/acme/api/issues/2061",
    createdBy: "mlindqvist",
    createdAt: at(0),
    updatedAt: at(Math.min(time, merged)),
    ...(gated && {
      gate: {
        step: "approve-change",
        sendBackTo: "implement",
        message: "Open a pull request with this change?",
        waitingSince: at(gateAt),
        timeoutAt: at(gateAt + 24 * 3600),
        ...(approved && { decision: "GATE_DECISION_APPROVED", decidedBy: "mlindqvist", decidedAt: at(approvedAt) }),
      },
    }),
    ...(time >= judged && {
      pullRequest: {
        number: 2063,
        url: pullRequest,
        state: time >= merged ? "PULL_REQUEST_STATE_MERGED" : "PULL_REQUEST_STATE_OPEN",
        stateChangedAt: at(time >= merged ? merged : judged),
        ...(time >= merged ? { mergedBy: "jidoka" } : { waitsForChecks: time >= handedOver }),
      },
    }),
    ...(time >= handedOver && {
      mergeGate: { decision: "MERGE_DECISION_APPROVE", risk: "MERGE_RISK_LOW", reason: "Three lines in one handler. It reverts cleanly." },
    }),
  };
}

function jobAnswer(time, approvedAt) {
  const runs = runsAt(time, approvedAt).map(({ run }) => run);
  const history = [{ id: "1", kind: "HISTORY_KIND_REQUEST", author: "mlindqvist", body: "GET /v1/webhooks/{id} returns 500 for an ID that does not exist. Return 404 instead.", createdAt: at(0), consumedByRun: "run_1" }];
  if (time >= approvedAt) history.push({ id: "2", kind: "HISTORY_KIND_COMMENT", author: "mlindqvist", body: 'Approved gate "approve-change".', createdAt: at(approvedAt), consumedByRun: "run_2" });
  return { job: jobAt(time, approvedAt), history, runs, steps: planned };
}

const gateChange = {
  runId: "run_1",
  commits: [{
    sha: headSha,
    subject: "Return 404 for unknown webhook IDs",
    files: [{
      path: "internal/webhooks/handler.go",
      kind: "FILE_CHANGE_KIND_MODIFIED",
      hunks: [{
        oldStart: 38,
        newStart: 38,
        lines: [
          " hook, err := s.store.Webhook(ctx, id)",
          "+if errors.Is(err, store.ErrNotFound) {",
          "+\treturn problem.NotFound(\"webhook\")",
          "+}",
          " if err != nil {",
        ],
      }],
    }],
  }],
};

const factory = loadScenario("factory");
const shownJobs = new Set(["j_dep_bump", "j_retried", "j_csp_header"]);

function boardAt(time, approvedAt, reply) {
  const jobs = reply.jobs.filter((job) => shownJobs.has(job.id));
  if (time >= 0) jobs.unshift(jobAt(time, approvedAt));
  return { ...reply, jobs, total: jobs.length, counts: { queued: time >= 0 ? 1 : 0, done: 3 } };
}

export function answer(time, approvedAt, method, href, body) {
  const url = new URL(href);
  const message = JSON.parse(body || url.searchParams.get("message") || "{}");
  const procedure = url.pathname.split("/").at(-1);
  if (procedure === "ListRunEvents") {
    const events = runsAt(time, approvedAt).find(({ run }) => run.id === message.runId)?.events;
    if (events) return { status: 200, body: { events: events.slice(Number(message.afterCursor ?? 0)), nextCursor: String(events.length) } };
  }
  if (message.jobId === jobId) {
    if (procedure === "GetJob") return { status: 200, body: jobAnswer(time, approvedAt) };
    if (procedure === "GetGateChange") return { status: 200, body: gateChange };
    if (procedure === "ApproveGate") return { status: 200, body: { job: jobAt(time, approvedAt) } };
  }
  const reply = respond(factory, method, href, body);
  return procedure === "ListJobs" ? { ...reply, body: boardAt(time, approvedAt, reply.body) } : reply;
}
