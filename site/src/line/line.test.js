import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import { lampStates, outcomes, words } from "./outcomes.js";
import { describeSteps, stepNames } from "./steps.js";

const source = readFileSync(new URL("../../../examples/factory/pipelines/default.yaml", import.meta.url), "utf8");
const names = stepNames(source);

test("the steps come from the default pipeline, in its order", () => {
  assert.deepEqual(names, ["checkout", "implement", "check", "publish", "merge-gate", "merge"]);
});

test("only the list under steps counts", () => {
  assert.deepEqual(stepNames("inputs:\n  - name: x\nsteps:\n  # why\n  - name: a\n    run: |\n      - name: b\non_merge:\n  - name: c\n"), ["a"]);
});

test("a pipeline that the page cannot read fails", () => {
  assert.throws(() => stepNames("description: x\n"), /has no steps/);
  assert.throws(() => stepNames("steps:\n  - run: x\n    name: a\n"), /does not start with its name: - run: x/);
});

test("every step has a text", () => {
  const steps = describeSteps(names);
  assert.deepEqual(steps.map(({ name }) => name), names);
  assert.ok(steps.every(({ description }) => description));
});

test("a step without a text fails", () => {
  assert.throws(() => describeSteps([...names, "deploy"]), /no text for the step deploy/);
  assert.throws(() => describeSteps([...names, "constructor"]), /no text for the step constructor/);
});

test("a text without a step fails", () => {
  assert.throws(() => describeSteps(names.slice(1)), /has no step checkout/);
});

test("the lamps follow what happens to the job", () => {
  assert.deepEqual(lampStates(names, outcomes.pass), ["done", "done", "done", "done", "done", "done"]);
  assert.deepEqual(lampStates(names, outcomes.fail), ["done", "done", "stopped", "queued", "queued", "queued"]);
  assert.deepEqual(lampStates(names, outcomes.risk), ["done", "done", "done", "done", "done", "attention"]);
});

test("every lamp has a word", () => {
  for (const outcome of Object.values(outcomes)) {
    for (const state of lampStates(names, outcome)) assert.ok(words[state]);
  }
});

test("a job cannot stop at a step that is gone", () => {
  assert.throws(() => lampStates(["checkout"], outcomes.fail), /stops at check, which is not a step/);
});
