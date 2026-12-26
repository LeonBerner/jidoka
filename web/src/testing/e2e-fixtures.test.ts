import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";
import { fromJson, isMessage, type DescMessage, type JsonValue } from "@bufbuild/protobuf";
import { loadScenario, parseKey, respond, type FixtureResponse, type Scenario } from "../../e2e/fixtures.js";
import * as schemas from "./fixtures";

const fixtureDir = join(import.meta.dirname, "../../e2e/fixtures");
const scenarios = readdirSync(fixtureDir).filter(name => name.endsWith(".json"));

function schemaNamed(name: string): DescMessage | undefined {
  const found = Object.entries(schemas).find(([key]) => key === name)?.[1];
  return typeof found === "object" && "kind" in found && found.kind === "message" ? found : undefined;
}

const procedureOf = (pathname: string) => pathname.match(/^\/api\/tsune\.v1\.(?:JobService|RunService|AutomationService|PipelineService|AgentService|IdentityService|TeamService|TokenService|SetupService|InsightsService|RunnerService)\/(\w+)$/)?.[1];

function jobsIn(value: unknown): schemas.Job[] {
  if (typeof value !== "object" || value === null) return [];
  const inside = Object.values(value).flatMap(jobsIn);
  return isMessage(value, schemas.JobSchema) ? [value, ...inside] : inside;
}

for (const file of scenarios) {
  const { responses }: { responses: Record<string, FixtureResponse> } = JSON.parse(readFileSync(join(fixtureDir, file), "utf8"));
  for (const [key, response] of Object.entries(responses)) {
    const { pathname, message } = parseKey(key);
    const procedure = procedureOf(pathname);
    // A borrowed answer is checked in the scenario it comes from.
    if (!procedure || response.from) continue;

    test(`${file}: ${key}`, () => {
      const request = schemaNamed(`${procedure}RequestSchema`);
      const reply = schemaNamed(`${procedure}ResponseSchema`);
      expect(request && reply, `the contract has no procedure ${procedure}`).toBeTruthy();
      if (!request || !reply) throw new Error(`the contract has no procedure ${procedure}`);
      fromJson(request, message);
      // An error is a Connect error body, which has no schema.
      if (response.status && response.status !== 200) {
        expect(Object.keys(response.body ?? {}).sort()).toStrictEqual(["code", "message"]);
        return;
      }
      const answer = fromJson(reply, response.body ?? null);
      for (const job of jobsIn(answer)) {
        expect(schemas.JobGroup[job.group], `${job.id} has the group that the server gives it`).toBe(schemas.JobGroup[schemas.serverGroup(job.state, job.pullRequest?.waitsForChecks)]);
      }
      if (isMessage(answer, schemas.ListJobsResponseSchema) && !("states" in Object(message))) {
        const needsPerson = answer.jobs.filter(job => job.group === schemas.JobGroup.NEEDS_PERSON).length;
        expect(answer.counts?.needsPerson, "the count is that of the jobs in the group").toBe(needsPerson);
      }
    });
  }
}

test("the default pipeline in every scenario has the steps of the one that Tsune ships", () => {
  const file = readFileSync(join(import.meta.dirname, "../../../examples/factory/pipelines/default.yaml"), "utf8");
  const shipped = [...file.matchAll(/^ {2}- name: (\S+)$/gm)].map(([, name]) => name);
  expect(shipped).toContain("implement");
  for (const name of ["empty", "factory", "pipelines-detail"]) {
    const { body } = respond(loadScenario(name), "GET", "/api/tsune.v1.PipelineService/ListPipelines");
    const { pipelines } = fromJson(schemas.ListPipelinesResponseSchema, body);
    expect(pipelines.find(pipeline => pipeline.name === "default")?.steps.map(step => step.name), name).toStrictEqual(shipped);
  }
});

test("a key with a message answers the requests whose fields equal it, and the key naming the most fields wins", () => {
  const answer = (body: JsonValue) => ({ body });
  const scenario: Scenario = {
    name: "test",
    description: "",
    responses: {
      "GET /api/tsune.v1.JobService/ListJobs": answer("any"),
      'GET /api/tsune.v1.JobService/ListJobs {"view":"JOB_LIST_VIEW_BOARD"}': answer("board"),
      'GET /api/tsune.v1.JobService/ListJobs {"view":"JOB_LIST_VIEW_BOARD","states":["JOB_STATE_FAILED"]}': answer("failed board"),
      'POST /api/tsune.v1.JobService/CancelJob {"jobId":"j_1"}': answer("cancelled"),
    },
  };
  const list = (message: Record<string, JsonValue>) => respond(scenario, "GET", `/api/tsune.v1.JobService/ListJobs?connect=v1&encoding=json&message=${encodeURIComponent(JSON.stringify(message))}`).body;
  expect(list({})).toBe("any");
  expect(list({ view: "JOB_LIST_VIEW_LIST" })).toBe("any");
  expect(list({ view: "JOB_LIST_VIEW_BOARD", doneLimit: 20 })).toBe("board");
  expect(list({ view: "JOB_LIST_VIEW_BOARD", states: ["JOB_STATE_FAILED"] })).toBe("failed board");
  expect(list({ view: "JOB_LIST_VIEW_BOARD", states: ["JOB_STATE_DONE"] })).toBe("board");
  expect(respond(scenario, "POST", "/api/tsune.v1.JobService/CancelJob", '{"jobId":"j_1","extra":1}').body).toBe("cancelled");
  expect(respond(scenario, "POST", "/api/tsune.v1.JobService/CancelJob", '{"jobId":"j_2"}').status).toBe(404);
});

test("a scenario that answers a procedure replaces everything its base answers for it", () => {
  const { responses } = loadScenario("error");
  const listJobs = Object.keys(responses).filter(key => key.includes("JobService/ListJobs"));
  expect(listJobs).toStrictEqual(["GET /api/tsune.v1.JobService/ListJobs"]);
});

test("a key answered from another scenario takes every key that scenario answers its path with", () => {
  const stats = (name: string) => Object.entries(loadScenario(name).responses).filter(([key]) => key.includes("InsightsService/GetStats"));
  expect(stats("no-jobs")).toStrictEqual(stats("empty"));
  expect(stats("no-jobs").length).toBeGreaterThan(1);
});
