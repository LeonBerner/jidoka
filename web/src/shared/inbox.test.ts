import { expect, test } from "vitest";
import { job, JobGroup, JobSort, JobState, me as meMessage, UserRole } from "@/testing/fixtures";
import { canDecideGates, failedWindowMillis, inboxItems, inboxRequest, viewerHandle } from "./inbox";
import { create } from "@bufbuild/protobuf";
import { OverBudgetSchema } from "@/gen/tsune/v1/jobs_pb";

const now = Date.parse("2026-06-01T12:00:00Z");
const me = meMessage({ user: { githubLogin: "maya" } });
const tokenMe = (name: string) => meMessage({ tokenName: name });
const gate = (id: string, since: string) => job({ id, state: JobState.WAITING, createdBy: "deploy-bot", updatedAt: since, gate: { step: "approve", waitingSince: since } });
const failed = (id: string, by: string, at: string) => job({ id, state: JobState.FAILED, createdBy: by, updatedAt: at });

const held = (id: string, since: string, waitsForChecks = false) => job({ id, state: JobState.PR_READY, updatedAt: since, pullRequest: { number: 7, stateChangedAt: since, waitsForChecks } });

test("the inbox asks for the waiting, held and failed jobs, the most recently changed first", () => {
  expect(inboxRequest).toStrictEqual({ states: [JobState.WAITING, JobState.PR_READY, JobState.FAILED], sort: JobSort.UPDATED, limit: 100 });
});

test("the inbox holds every gate, then every pull request held for a person, longest waiting first, then my failed jobs, newest first", () => {
  const jobs = [
    failed("j_old_mine", "maya", "2026-05-31T09:00:00Z"),
    held("j_held_new", "2026-06-01T09:00:00Z"),
    gate("j_gate_new", "2026-06-01T11:00:00Z"),
    held("j_checks", "2026-06-01T07:00:00Z", true),
    failed("j_theirs", "omar", "2026-06-01T11:30:00Z"),
    failed("j_new_mine", "maya", "2026-06-01T10:00:00Z"),
    held("j_held_old", "2026-06-01T06:00:00Z"),
    gate("j_gate_old", "2026-06-01T08:00:00Z"),
  ];
  const items = inboxItems(jobs, { me, role: UserRole.ADMIN, now });
  expect(items.map(item => [item.kind, item.job.id]), "a pull request that waits for its checks waits on no one").toStrictEqual([
    ["gate", "j_gate_old"], ["gate", "j_gate_new"], ["hold", "j_held_old"], ["hold", "j_held_new"], ["failed", "j_new_mine"], ["failed", "j_old_mine"],
  ]);
});

test("a pull request is in the inbox when the server says that it needs a person", () => {
  const ready = (id: string, waitsForChecks: boolean, group: JobGroup) => job({ id, state: JobState.PR_READY, updatedAt: "2026-06-01T09:00:00Z", pullRequest: { number: 7, waitsForChecks }, group });
  const items = inboxItems([ready("j_working", false, JobGroup.WORKING), ready("j_asks", true, JobGroup.NEEDS_PERSON)], { me, role: UserRole.ADMIN, now });
  expect(items.map(item => [item.kind, item.job.id])).toStrictEqual([["hold", "j_asks"]]);
});

test("a held push waits on everyone who may run jobs, and stays its starter's failure for a viewer", () => {
  const push = (id: string, by: string, at: string) => job({ id, state: JobState.FAILED, createdBy: by, updatedAt: at, heldPush: { step: "publish", findings: ["changes protected path go.mod"] } });
  const jobs = [
    failed("j_mine", "maya", "2026-06-01T10:00:00Z"),
    push("j_push_new", "maya", "2026-06-01T11:00:00Z"),
    push("j_push_old", "nightly", "2026-06-01T09:00:00Z"),
    push("j_push_stale", "nightly", "2026-05-01T09:00:00Z"),
    held("j_held", "2026-06-01T11:30:00Z"),
  ];
  const kinds = (role: UserRole) => inboxItems(jobs, { me, role, now }).map(item => [item.kind, item.job.id]);
  expect(kinds(UserRole.MEMBER)).toStrictEqual([["hold", "j_held"], ["push", "j_push_old"], ["push", "j_push_new"], ["failed", "j_mine"]]);
  expect(kinds(UserRole.VIEWER)).toStrictEqual([["failed", "j_push_new"], ["failed", "j_mine"]]);
});

test("a failure leaves the inbox a week after it happened", () => {
  const edge = new Date(now - failedWindowMillis).toISOString();
  const older = new Date(now - failedWindowMillis - 1000).toISOString();
  const items = inboxItems([failed("j_edge", "maya", edge), failed("j_older", "maya", older)], { me, role: UserRole.ADMIN, now });
  expect(items.map(item => item.job.id)).toStrictEqual(["j_edge"]);
});

test("a viewer cannot decide gates, so neither gates nor held pull requests wait on them", () => {
  expect(canDecideGates(UserRole.VIEWER)).toBe(false);
  for (const role of [UserRole.ADMIN, UserRole.MEMBER]) expect(canDecideGates(role), String(role)).toBe(true);
  expect(inboxItems([gate("j_gate", "2026-06-01T11:00:00Z"), held("j_held", "2026-06-01T11:00:00Z")], { me, role: UserRole.VIEWER, now })).toStrictEqual([]);
});

test("a token's failures are found by the token's name", () => {
  expect(viewerHandle(tokenMe("ci-bot"))).toBe("ci-bot");
  expect(viewerHandle(null)).toBe("");
  const items = inboxItems([failed("j_1", "ci-bot", "2026-06-01T11:00:00Z")], { me: tokenMe("ci-bot"), role: UserRole.ADMIN, now });
  expect(items.map(item => item.kind)).toStrictEqual(["failed"]);
  expect(inboxItems([failed("j_1", "", "2026-06-01T11:00:00Z")], { me: null, role: UserRole.ADMIN, now }), "nobody signed in owns an anonymous job").toStrictEqual([]);
});

const fields = { scope: "job", unit: "tokens", limit: 2_000_000, spent: 2_100_000, step: "implement" };
const over = create(OverBudgetSchema, fields);

const overBudget = (id: string, source: string, by: string) => job({ id, state: JobState.FAILED, source, createdBy: by, updatedAt: "2026-06-01T11:00:00Z", overBudget: fields });

test("an automation's job over budget waits on every member and admin, and a person's on them", () => {
  const jobs = [overBudget("j_nightly", "schedule", "schedule"), overBudget("j_linked", "trigger", "trigger"), overBudget("j_mine", "web", "maya"), overBudget("j_theirs", "web", "omar")];
  const kinds = (role: UserRole) => inboxItems(jobs, { me, role, now }).map(item => [item.kind, item.job.id]);
  for (const role of [UserRole.ADMIN, UserRole.MEMBER]) {
    expect(kinds(role), String(role)).toStrictEqual([["budget", "j_nightly"], ["budget", "j_linked"], ["budget", "j_mine"]]);
  }
  expect(kinds(UserRole.VIEWER), "a viewer cannot run it again, so it is their failure").toStrictEqual([["failed", "j_mine"]]);
});
