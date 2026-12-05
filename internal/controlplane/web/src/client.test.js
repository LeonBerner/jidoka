import assert from "node:assert/strict";
import test from "node:test";
import { connectFailure, connectReply } from "./test-fixtures.js";
import { testVite } from "./test-vite.js";

async function load() {
  const server = await testVite();
  return server.ssrLoadModule("/src/client.ts");
}

test("a read is a GET of the procedure under /api, answered in JSON", async context => {
  const requests = [];
  context.mock.method(globalThis, "fetch", async (url, init) => {
    requests.push({ url: String(url), method: init.method });
    return connectReply({ runners: [{ name: "mac-mini", lastContact: "2026-06-01T12:00:00Z" }], queue: { waiting: 2 } });
  });
  const { runners } = await load();
  const fleet = await runners.listRunners({});
  assert.equal(requests.length, 1);
  assert.equal(requests[0].method, "GET");
  assert.match(requests[0].url, /^\/api\/jidoka\.v1\.RunnerService\/ListRunners\?/);
  assert.equal(fleet.runners[0].name, "mac-mini");
  assert.equal(fleet.runners[0].lastContact.seconds, BigInt(Date.parse("2026-06-01T12:00:00Z") / 1000));
  assert.deepEqual(fleet.runners[0].jobs, [], "what the API leaves out is empty, not missing");
  assert.equal(fleet.queue.waiting, 2);
});

test("a call that changes something is a POST with a JSON body", async context => {
  const requests = [];
  context.mock.method(globalThis, "fetch", async (url, init) => {
    requests.push({ url: String(url), method: init.method, headers: new Headers(init.headers) });
    return connectReply({});
  });
  const { runners } = await load();
  await runners.removeRunner({ name: "old-laptop" });
  assert.equal(requests[0].method, "POST");
  assert.equal(requests[0].url, "/api/jidoka.v1.RunnerService/RemoveRunner");
  assert.equal(requests[0].headers.get("content-type"), "application/json");
});

test("a call the control plane does not authenticate is the signed-out state", async context => {
  context.mock.method(globalThis, "fetch", async () => connectFailure("unauthenticated", "a token is required"));
  const { runners, SignedOutError } = await load();
  await assert.rejects(runners.listRunners({}), SignedOutError);
});

test("any other failure says what the server said, without the code in front", async context => {
  context.mock.method(globalThis, "fetch", async () => connectFailure("failed_precondition", 'runner "old-laptop" is online, so it cannot be removed; stop it first'));
  const { runners, describeError } = await load();
  const failure = await runners.removeRunner({ name: "old-laptop" }).catch(error => error);
  assert.match(failure.message, /^\[failed_precondition\]/);
  assert.equal(describeError(failure), 'runner "old-laptop" is online, so it cannot be removed; stop it first');
  assert.equal(describeError(new Error("offline")), "offline");
});
