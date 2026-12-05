// The browser fixtures stand in for the control plane, so they must say what the
// control plane's contract says. Every request key and response body for the
// services is read through the generated schemas, which refuse a field
// the contract does not have: renaming a field in api/jidoka/v1 fails here, not
// as a blank screen in the browser.
import assert from "node:assert/strict";
import { readdirSync, readFileSync } from "node:fs";
import test from "node:test";
import { fromJson } from "@bufbuild/protobuf";
import { loadScenario, parseKey, respond } from "../e2e/fixtures.js";
import { contract } from "./test-fixtures.js";

const schemas = await contract();
const fixtureDir = new URL("../e2e/fixtures/", import.meta.url);
const scenarios = readdirSync(fixtureDir).filter(name => name.endsWith(".json"));

const procedureOf = pathname => pathname.match(/^\/api\/jidoka\.v1\.(?:JobService|RunService|AutomationService|PipelineService|AgentService|IdentityService|TeamService|TokenService|SetupService|InsightsService)\/(\w+)$/)?.[1];

for (const file of scenarios) {
  const { responses } = JSON.parse(readFileSync(new URL(file, fixtureDir), "utf8"));
  for (const [key, response] of Object.entries(responses)) {
    const { pathname, message } = parseKey(key);
    const procedure = procedureOf(pathname);
    if (!procedure) continue;

    test(`${file}: ${key}`, () => {
      const request = schemas[`${procedure}RequestSchema`];
      const reply = schemas[`${procedure}ResponseSchema`];
      assert.ok(request && reply, `the contract has no procedure ${procedure}`);
      fromJson(request, message);
      // An error is a Connect error body, which has no schema.
      if (response.status && response.status !== 200) {
        assert.deepEqual(Object.keys(response.body).sort(), ["code", "message"]);
        return;
      }
      fromJson(reply, response.body);
    });
  }
}

test("a key with a message answers the requests whose fields equal it, and the key naming the most fields wins", () => {
  const answer = body => ({ body });
  const scenario = {
    name: "test",
    responses: {
      "GET /api/jidoka.v1.JobService/ListJobs": answer("any"),
      'GET /api/jidoka.v1.JobService/ListJobs {"view":"JOB_LIST_VIEW_BOARD"}': answer("board"),
      'GET /api/jidoka.v1.JobService/ListJobs {"view":"JOB_LIST_VIEW_BOARD","states":["JOB_STATE_FAILED"]}': answer("failed board"),
      'POST /api/jidoka.v1.JobService/CancelJob {"jobId":"t_1"}': answer("cancelled"),
    },
  };
  const list = message => respond(scenario, "GET", `/api/jidoka.v1.JobService/ListJobs?connect=v1&encoding=json&message=${encodeURIComponent(JSON.stringify(message))}`).body;
  assert.equal(list({}), "any");
  assert.equal(list({ view: "JOB_LIST_VIEW_LIST" }), "any");
  assert.equal(list({ view: "JOB_LIST_VIEW_BOARD", doneLimit: 20 }), "board");
  assert.equal(list({ view: "JOB_LIST_VIEW_BOARD", states: ["JOB_STATE_FAILED"] }), "failed board");
  assert.equal(list({ view: "JOB_LIST_VIEW_BOARD", states: ["JOB_STATE_DONE"] }), "board");
  assert.equal(respond(scenario, "POST", "/api/jidoka.v1.JobService/CancelJob", '{"jobId":"t_1","extra":1}').body, "cancelled");
  assert.equal(respond(scenario, "POST", "/api/jidoka.v1.JobService/CancelJob", '{"jobId":"t_2"}').status, 404);
});

test("a scenario that answers a procedure replaces everything its base answers for it", () => {
  const { responses } = loadScenario("error");
  const listJobs = Object.keys(responses).filter(key => key.includes("JobService/ListJobs"));
  assert.deepEqual(listJobs, ["GET /api/jidoka.v1.JobService/ListJobs"]);
});
