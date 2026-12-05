import assert from "node:assert/strict";
import test from "node:test";
import { contract } from "./test-fixtures.js";
import { testVite } from "./test-vite.js";

const { JobState, PullRequestState } = await contract();
const { ticketAsJob } = await (await testVite()).ssrLoadModule("/src/automations/ticket-job.ts");
const { jobState } = await (await testVite()).ssrLoadModule("/src/jobs.ts");

const ticket = (fields = {}) => ({ id: "t_1", title: "nightly-review", repo: "owner/app", state: "working", created_at: "2026-06-01T12:00:00Z", updated_at: "2026-06-01T12:05:00Z", ...fields });

test("a working ticket is running once a runner holds it, and queued until then", () => {
  assert.equal(ticketAsJob(ticket(), true).state, JobState.RUNNING);
  assert.equal(ticketAsJob(ticket(), false).state, JobState.QUEUED);
});

test("the other ticket states map to the job's, and an unknown one is a failure", () => {
  const stateOf = state => ticketAsJob(ticket({ state }), false).state;
  assert.equal(stateOf("waiting"), JobState.WAITING);
  assert.equal(stateOf("pr_ready"), JobState.PR_READY);
  assert.equal(stateOf("done"), JobState.DONE);
  assert.equal(stateOf("cancelled"), JobState.CANCELLED);
  assert.equal(stateOf("failed"), JobState.FAILED);
  assert.equal(stateOf("surprise"), JobState.FAILED);
});

test("a pull request waits for checks unless its shipping record holds it for a person", () => {
  const ready = shipping => jobState(ticketAsJob(ticket({ state: "pr_ready", pr_number: 7, pr_state: "open", shipping }), false));
  assert.equal(ready('{"since":"2026-06-01T12:00:00Z","head":"abc"}'), "waiting_for_ci");
  assert.equal(ready('{"hold":"merge gate requires human review"}'), "needs_you");
  assert.equal(ready(undefined), "needs_you");
  assert.equal(ready("not json"), "needs_you");
  const job = ticketAsJob(ticket({ state: "pr_ready", pr_number: 7, pr_state: "merged", pr_url: "https://github.com/owner/app/pull/7" }), false);
  assert.deepEqual([job.pullRequest.number, job.pullRequest.state, job.pullRequest.url], [7, PullRequestState.MERGED, "https://github.com/owner/app/pull/7"]);
});

test("the ticket's gate, times and title carry over", () => {
  const job = ticketAsJob(ticket({ state: "waiting", gate: { step: "deploy", message: "Promote?" } }), false);
  assert.deepEqual([job.id, job.title, job.repository], ["t_1", "nightly-review", "owner/app"]);
  assert.deepEqual([job.gate.step, job.gate.message], ["deploy", "Promote?"]);
  assert.equal(Number(job.updatedAt.seconds), Date.parse("2026-06-01T12:05:00Z") / 1000);
  assert.equal(ticketAsJob(ticket({ created_at: undefined }), false).createdAt, undefined);
});
