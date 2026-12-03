// Fixture scenarios answer the app's /api/* calls without a Go server.
//
// Each e2e/fixtures/<scenario>.json holds "responses", keyed by
// "<METHOD> <path>[?<query>]". A key with a query matches only when every
// parameter it names has that value; the key that names the most parameters
// wins, and a key without a query matches any. A scenario can extend another
// and replace some of its responses.
import { readFileSync, readdirSync } from "node:fs";

const fixtureDir = new URL("./fixtures/", import.meta.url);

// now is the moment every fixture is written against. The browser's clock is
// held here so "9m ago" reads the same on every run.
export const now = "2026-06-01T12:00:00.000Z";

export const scenarioNames = readdirSync(fixtureDir).filter(name => name.endsWith(".json")).map(name => name.slice(0, -".json".length)).sort();

export function loadScenario(name, seen = []) {
  if (seen.includes(name)) throw new Error(`fixture scenario ${[...seen, name].join(" -> ")} extends itself`);
  if (!scenarioNames.includes(name)) throw new Error(`no fixture scenario ${name}; have ${scenarioNames.join(", ")}`);
  const scenario = JSON.parse(readFileSync(new URL(`${name}.json`, fixtureDir), "utf8"));
  const base = scenario.extends ? loadScenario(scenario.extends, [...seen, name]).responses : {};
  return { name, description: scenario.description || "", responses: { ...base, ...scenario.responses } };
}

function parseKey(key) {
  const [method, target] = key.split(" ");
  const url = new URL(target, "http://fixture");
  return { method, pathname: url.pathname, params: [...url.searchParams] };
}

// respond answers one request from a loaded scenario. A request with no
// fixture gets a 404 whose error names the missing key, so a new API call
// shows up in the screenshot and in the failing test's output.
export function respond(scenario, method, href) {
  const url = new URL(href, "http://fixture");
  let best;
  for (const [key, response] of Object.entries(scenario.responses)) {
    const want = parseKey(key);
    if (want.method !== method || want.pathname !== url.pathname) continue;
    if (!want.params.every(([name, value]) => url.searchParams.get(name) === value)) continue;
    if (!best || want.params.length > best.params) best = { params: want.params.length, response };
  }
  if (!best) return { status: 404, body: { error: `no fixture for ${method} ${url.pathname}${url.search} in scenario ${scenario.name}` } };
  const { status = 200, body = null } = best.response;
  return { status, body: eventsAfter(body, url) };
}

// A run's events are paged by cursor, and a live run polls for more. Asking
// past the fixture's cursor returns no events, so polling never repeats them.
function eventsAfter(body, url) {
  if (!url.pathname.endsWith("/events") || !Array.isArray(body?.events)) return body;
  const after = Number(url.searchParams.get("after") || 0);
  return after >= body.cursor ? { events: [], cursor: body.cursor } : body;
}
