// Fixture scenarios answer the app's /api/* calls without a Go server.
//
// Each e2e/fixtures/<scenario>.json holds "responses", keyed by
// "<METHOD> <path>[?<query>][ <message>]". A key matches a request when the
// method and path are the same and
//
//   - every query parameter the key names has that value, and
//   - every field of the key's message, a JSON object written after the path,
//     equals the same field of the request's Connect message: the "message"
//     query parameter of a GET, the JSON body of a POST. Other fields of the
//     request do not matter, so `{"view":"JOB_LIST_VIEW_BOARD"}` answers every
//     board request, whatever else it asks for.
//
// The key that names the most parameters and fields wins, and a key that names
// none matches any request to its path. A scenario can extend another. A path
// it answers replaces everything its base answers for that path, so one key
// can fail every call to a procedure. A key answered with {"from": "<scenario>"}
// takes every key that scenario answers its path with.
import { readFileSync, readdirSync } from "node:fs";

const fixtureDir = new URL("./fixtures/", import.meta.url);

// now is the moment every fixture is written against. The browser's clock is
// held here so "9m ago" reads the same on every run.
export const now = "2026-06-01T12:00:00.000Z";

export const scenarioNames = readdirSync(fixtureDir).filter(name => name.endsWith(".json")).map(name => name.slice(0, -".json".length)).sort();

export function loadScenario(name, seen = []) {
  if (seen.includes(name)) throw new Error(`fixture scenario ${[...seen, name].join(" -> ")} refers to itself`);
  if (!scenarioNames.includes(name)) throw new Error(`no fixture scenario ${name}; have ${scenarioNames.join(", ")}`);
  const scenario = JSON.parse(readFileSync(new URL(`${name}.json`, fixtureDir), "utf8"));
  const own = Object.entries(scenario.responses).flatMap(([key, response]) => response.from ? borrow(key, loadScenario(response.from, [...seen, name])) : [[key, response]]);
  const base = scenario.extends ? loadScenario(scenario.extends, [...seen, name]).responses : {};
  const answered = new Set(own.map(([key]) => routeOf(key)));
  const inherited = Object.fromEntries(Object.entries(base).filter(([key]) => !answered.has(routeOf(key))));
  return { name, description: scenario.description || "", responses: { ...inherited, ...Object.fromEntries(own) } };
}

// borrow is every key another scenario answers the route of key with.
function borrow(key, from) {
  const keys = Object.entries(from.responses).filter(([theirs]) => routeOf(theirs) === routeOf(key));
  if (!keys.length) throw new Error(`fixture scenario ${from.name} does not answer ${routeOf(key)}`);
  return keys;
}

// isStream says a procedure answers with a stream of messages, not one. A
// fixture says nothing on a stream, and neither does a scenario: the app waits
// on it, as it does on a control plane with no change to report. The request's
// framed body is not JSON, so it is never read as a fixture's message.
export const isStream = pathname => /\/jidoka\.v1\.JobService\/Watch(Jobs|Job)$/.test(pathname);

// parseKey splits a fixture key into what a request must match.
export function parseKey(key) {
  const [method, target, ...message] = key.split(" ");
  const url = new URL(target, "http://fixture");
  return { method, pathname: url.pathname, params: [...url.searchParams], message: message.length ? JSON.parse(message.join(" ")) : {} };
}

// routeOf is the method and path a key answers.
function routeOf(key) {
  const { method, pathname } = parseKey(key);
  return `${method} ${pathname}`;
}

// requestMessage is the Connect message a request carries: the JSON body of a
// POST, the "message" parameter of a GET. A request without one has no fields.
function requestMessage(url, body) {
  const text = body || url.searchParams.get("message");
  return text ? JSON.parse(text) : {};
}

const sameJson = (a, b) => JSON.stringify(a) === JSON.stringify(b);

// respond answers one request from a loaded scenario. A request with no
// fixture gets a 404 whose error names the missing key, so a new API call
// shows up in the screenshot and in the failing test's output.
export function respond(scenario, method, href, body) {
  const url = new URL(href, "http://fixture");
  const message = requestMessage(url, body);
  let best;
  for (const [key, response] of Object.entries(scenario.responses)) {
    const want = parseKey(key);
    if (want.method !== method || want.pathname !== url.pathname) continue;
    if (!want.params.every(([name, value]) => url.searchParams.get(name) === value)) continue;
    if (!Object.entries(want.message).every(([field, value]) => sameJson(message[field], value))) continue;
    const named = want.params.length + Object.keys(want.message).length;
    if (!best || named > best.named) best = { named, response };
  }
  if (!best) {
    const missing = `no fixture for ${method} ${url.pathname}${url.search}${body ? ` ${body}` : ""} in scenario ${scenario.name}`;
    return { status: 404, body: { error: missing, code: "not_found", message: missing } };
  }
  const { status = 200, body: reply = null } = best.response;
  return { status, body: eventsAfter(reply, url, message) };
}

// A run's events are paged by cursor, and a live run polls for more. Asking
// from the fixture's cursor on returns no events, so polling never repeats them.
function eventsAfter(body, url, message) {
  if (!url.pathname.endsWith("/ListRunEvents") || !Array.isArray(body?.events)) return body;
  return Number(message.afterCursor || 0) >= Number(body.nextCursor || 0) ? { events: [], nextCursor: body.nextCursor } : body;
}
