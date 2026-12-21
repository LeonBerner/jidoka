// Each e2e/fixtures/<scenario>.json holds "responses", keyed by
// "<METHOD> <path>[?<query>][ <message>]". A key matches a request whose query
// and Connect message hold every parameter and field that the key names. The
// key that names the most wins.
import { readFileSync, readdirSync } from "node:fs";

const fixtureDir = new URL("./fixtures/", import.meta.url);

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

function borrow(key, from) {
  const keys = Object.entries(from.responses).filter(([theirs]) => routeOf(theirs) === routeOf(key));
  if (!keys.length) throw new Error(`fixture scenario ${from.name} does not answer ${routeOf(key)}`);
  return keys;
}

// A stream's framed body is not JSON, so it is never read as a fixture's message.
export const isStream = pathname => /\/jidoka\.v1\.JobService\/Watch(Jobs|Job)$/.test(pathname);

export function parseKey(key) {
  const [method, target, ...message] = key.split(" ");
  const url = new URL(target, "http://fixture");
  return { method, pathname: url.pathname, params: [...url.searchParams], message: message.length ? JSON.parse(message.join(" ")) : {} };
}

function routeOf(key) {
  const { method, pathname } = parseKey(key);
  return `${method} ${pathname}`;
}

function requestMessage(url, body) {
  const text = body || url.searchParams.get("message");
  return text ? JSON.parse(text) : {};
}

const sameJson = (a, b) => JSON.stringify(a) === JSON.stringify(b);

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

function eventsAfter(body, url, message) {
  if (!url.pathname.endsWith("/ListRunEvents") || !Array.isArray(body?.events)) return body;
  return Number(message.afterCursor || 0) >= Number(body.nextCursor || 0) ? { events: [], nextCursor: body.nextCursor } : body;
}
