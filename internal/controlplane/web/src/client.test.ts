import { expect, test, vi } from "vitest";
import { connectFailure, connectReply } from "./test-fixtures";

async function load() {
  return (await import("@/client"));
}

test("a read is a GET of the procedure under /api, answered in JSON", async context => {
  const requests: { url: string; method?: string }[] = [];
  vi.spyOn(globalThis, "fetch").mockImplementation(async (url, init) => {
    requests.push({ url: String(url), method: init?.method });
    return connectReply({ runners: [{ name: "mac-mini", lastContact: "2026-06-01T12:00:00Z" }], queue: { waiting: 2 } });
  });
  const { runners } = await load();
  const fleet = await runners.listRunners({});
  expect(requests.length).toBe(1);
  expect(requests[0].method).toBe("GET");
  expect(requests[0].url).toMatch(/^\/api\/jidoka\.v1\.RunnerService\/ListRunners\?/);
  expect(fleet.runners[0]?.name).toBe("mac-mini");
  expect(fleet.runners[0]?.lastContact?.seconds).toBe(BigInt(Date.parse("2026-06-01T12:00:00Z") / 1000));
  expect(fleet.runners[0]?.jobs, "what the API leaves out is empty, not missing").toStrictEqual([]);
  expect(fleet.queue?.waiting).toBe(2);
});

test("a call that changes something is a POST with a JSON body", async context => {
  const requests: { url: string; method?: string; headers: Headers }[] = [];
  vi.spyOn(globalThis, "fetch").mockImplementation(async (url, init) => {
    requests.push({ url: String(url), method: init?.method, headers: new Headers(init?.headers) });
    return connectReply({});
  });
  const { runners } = await load();
  await runners.removeRunner({ name: "old-laptop" });
  expect(requests[0].method).toBe("POST");
  expect(requests[0].url).toBe("/api/jidoka.v1.RunnerService/RemoveRunner");
  expect(requests[0].headers.get("content-type")).toBe("application/json");
});

test("a call the control plane does not authenticate is the signed-out state", async context => {
  vi.spyOn(globalThis, "fetch").mockImplementation(async () => connectFailure("unauthenticated", "a token is required"));
  const { runners, SignedOutError } = await load();
  await expect(runners.listRunners({})).rejects.toBeInstanceOf(SignedOutError);
});

test("any other failure says what the server said, without the code in front", async context => {
  vi.spyOn(globalThis, "fetch").mockImplementation(async () => connectFailure("failed_precondition", 'runner "old-laptop" is online, so it cannot be removed; stop it first'));
  const { runners, describeError } = await load();
  const failure = await runners.removeRunner({ name: "old-laptop" }).catch(error => error);
  expect(failure.message).toMatch(/^\[failed_precondition\]/);
  expect(describeError(failure)).toBe('runner "old-laptop" is online, so it cannot be removed; stop it first');
  expect(describeError(new Error("offline"))).toBe("offline");
});
