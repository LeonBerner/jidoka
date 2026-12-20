import { expect, test } from "vitest";
import React from "react";
import { JobView } from "@/job/page";
import { checksLine, depthOf, laterLine, workCount } from "@/job/work";
import { staticHtml } from "./test-dom";
import { JobState, PullRequestState, RunState, StepKind, StepState, UserRole, child, getJob, job, run, step } from "./test-fixtures";

const now = "2026-05-30T12:00:00Z";
const pr = (number: number, state: PullRequestState, repo: string) => ({ number, state, url: `https://github.com/${repo}/pull/${number}` });

// A plan in acme/home. It started two jobs: one merged, and one open with a
// failed check. The merged one started a job. One more job waits for the open
// one to merge.
const work = () => [
  child({ id: "j_api", parentId: "j_plan", repo: "acme/payments-api", pipeline: "change", title: "Return the currency", state: JobState.DONE, triggerOrigin: "start-work", pullRequest: pr(32, PullRequestState.MERGED, "acme/payments-api") }),
  child({ id: "j_docs", parentId: "j_api", repo: "acme/home", pipeline: "change", title: "Document the currency", state: JobState.RUNNING, triggerOrigin: "on_merge" }),
  child({
    id: "j_store", parentId: "j_plan", repo: "acme/storefront", pipeline: "change", title: "Show the currency", state: JobState.PR_READY, triggerOrigin: "start-work",
    pullRequest: pr(31, PullRequestState.OPEN, "acme/storefront"), checks: { passed: 3, failed: 1, pending: 1 },
    later: [{ repo: "acme/mobile", title: "Show it in the app", when: "on_merge" }, { repo: "acme/admin", when: "on_pr", willNotStart: "The job before it was cancelled" }],
  }),
];

const planView = () => staticHtml(React.createElement(JobView, {
  detail: getJob({
    job: job({ id: "j_plan", title: "Add a currency field everywhere", repository: "acme/home", pipeline: "plan", state: JobState.DONE, createdAt: now, updatedAt: now }),
    runs: [run({ id: "run_plan", state: RunState.SUCCEEDED, startedAt: now, endedAt: now, steps: [step({ name: "plan", state: StepState.SUCCEEDED })] })],
    children: work(),
  }),
}));

const linked = (html: string, id: string) => [...html.matchAll(/<li data-linked-job="(?<id>[^"]+)"[^>]*>(?<body>.*?)<\/li>(?=<li data-linked-job|<\/ul><\/section>)/g)].find(match => match.groups?.id === id)?.groups?.body ?? "";

test("a plan's page counts the work's merged pull requests out of every linked job that makes one", () => {
  expect(workCount(work())).toEqual({ merged: 1, total: 4 });
  expect(workCount([child({ id: "j_deploy", pipeline: "deploy" })]), "a deploy a merge started makes no pull request").toBeNull();
  expect(planView()).toMatch(/<h2 id="linked-jobs"[^>]*>Linked jobs<\/h2><p data-work-count="true"[^>]*>1 of 4 merged<\/p>/);
});

test("each linked job shows its repository, title, pull request and checks, after the job that started it", () => {
  const html = planView();
  expect(html.indexOf('data-linked-job="j_api"') < html.indexOf('data-linked-job="j_docs"')).toBeTruthy();
  expect(html.indexOf('data-linked-job="j_docs"') < html.indexOf('data-linked-job="j_store"')).toBeTruthy();
  expect(html).toMatch(/data-linked-job="j_docs"[^>]*data-depth="1"/);

  const store = linked(html, "j_store");
  expect(store).toMatch(/aria-label="Open job Show the currency">acme\/storefront<\/a>/);
  expect(store).toMatch(/Show the currency<\/p>/);
  expect(store).toMatch(/href="https:\/\/github.com\/acme\/storefront\/pull\/31"[^>]*aria-label="Pull request #31, open"/);
  expect(store).toMatch(/data-checks="stopped".*1 of 5 checks failed/);
  expect(store).toMatch(/Runs <code[^>]*>change<\/code>/);

  const api = linked(html, "j_api");
  expect(api).toMatch(/aria-label="Pull request #32, merged"/);
  expect(api, "a merged pull request's checks are not read").not.toMatch(/data-checks/);
});

test("a job that has not started says what it waits for, or why it never starts", () => {
  const store = linked(planView(), "j_store");
  expect(store).toMatch(/<li data-later-job="true" data-when="on_merge"[^>]*>.*acme\/mobile.*Show it in the app.*Waits for the pull request in acme\/storefront to merge/);
  expect(store).toMatch(/<li data-later-job="true" data-when="on_pr" data-will-not-start="true"[^>]*>.*acme\/admin.*Will not start\. The job before it was cancelled/);
  expect(laterLine({ repo: "x", title: "", when: "on_pr", willNotStart: "" } as never, "acme/api").text).toBe("Waits for the pull request in acme/api to open");
});

test("checks read as the worst state first", () => {
  expect(checksLine(undefined)).toBeNull();
  expect(checksLine({ passed: 0, failed: 0, pending: 0 } as never)).toEqual({ state: "queued", text: "No checks yet" });
  expect(checksLine({ passed: 2, failed: 0, pending: 1 } as never)).toEqual({ state: "running", text: "1 of 3 checks running" });
  expect(checksLine({ passed: 1, failed: 0, pending: 0 } as never)).toEqual({ state: "done", text: "1 check passed" });
  expect(checksLine({ passed: 4, failed: 0, pending: 0 } as never)).toEqual({ state: "done", text: "4 checks passed" });
});

test("depth counts the jobs between a linked job and the page's job", () => {
  const children = work();
  expect(children.map(each => depthOf(each, children, "j_plan"))).toEqual([0, 1, 0]);
});

test("the gate before a trigger step shows the jobs it starts, with each prompt in full", () => {
  const html = staticHtml(React.createElement(JobView, {
    role: UserRole.MEMBER,
    detail: getJob({
      job: job({
        id: "j_plan", title: "Add a currency field everywhere", repository: "acme/home", pipeline: "plan", state: JobState.WAITING, createdAt: now, updatedAt: now,
        gate: {
          step: "approve", message: "Start these jobs?", waitingSince: now,
          triggers: [{
            step: "start-work", from: "jobs.json",
            jobs: [
              { repo: "acme/payments-api", title: "Return the currency", prompt: "Add `currency` to GET /prices.\nKeep the old field.", pipeline: "careful", vars: { reference: "PAY-12" }, onMerge: [{ repo: "acme/storefront", prompt: "Show the currency." }] },
              { repo: "acme/home", prompt: "Document the field." },
            ],
          }],
        },
      }),
      runs: [run({ id: "run_plan", state: RunState.WAITING, startedAt: now, endedAt: now, steps: [step({ name: "approve", kind: StepKind.GATE, state: StepState.WAITING })] })],
    }),
  }));
  const gate = html.slice(html.indexOf("data-gate=\""));
  expect(gate).toMatch(/Approving starts 3 jobs from <code[^>]*>jobs\.json<\/code>/);
  expect(gate).toMatch(/<li data-planned-job="1"[^>]*>.*acme\/payments-api.*Runs <code[^>]*>careful<\/code>.*Return the currency.*reference=PAY-12.*<div data-planned-prompt="true"[^>]*aria-label="Prompt for acme\/payments-api"[^>]*>Add `currency` to GET \/prices\.\nKeep the old field\.<\/div>.*When its pull request merges.*<li data-planned-job="1\.on_merge\.1"[^>]*>.*acme\/storefront.*Show the currency\./s);
  expect(gate).toMatch(/<li data-planned-job="2"[^>]*>.*acme\/home.*Document the field\./s);
  expect(gate.indexOf("data-planned-job") < gate.indexOf(">Approve<"), "the jobs come before the decision").toBeTruthy();
});

test("a gate says when it cannot show the jobs, or when the trigger will fail", () => {
  const view = (trigger: Record<string, unknown>) => staticHtml(React.createElement(JobView, {
    detail: getJob({
      job: job({ id: "j_plan", title: "Plan", repository: "acme/home", state: JobState.WAITING, createdAt: now, updatedAt: now, gate: { step: "approve", triggers: [{ step: "start-work", from: "jobs.json", ...trigger }] } }),
    }),
  }));
  expect(view({ missing: true })).toMatch(/No step has written <code[^>]*>jobs\.json<\/code> yet, so this gate cannot show the jobs <code[^>]*>start-work<\/code> starts after it\./);
  expect(view({ invalid: "jobs.json: it is not a JSON array" })).toMatch(/<code[^>]*>start-work<\/code> will fail and start no job\. jobs\.json: it is not a JSON array/);
  expect(view({})).toMatch(/<code[^>]*>jobs\.json<\/code> lists no jobs, so <code[^>]*>start-work<\/code> starts none/);
});
