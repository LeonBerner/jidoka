// serve answers the built app from dist/ and its /api/* calls from one
// fixture scenario, with the page's clock held at the fixtures' now. Playwright
// replaces the API per page with page.route, so this scenario only matters to
// sloplint, which renders pages on its own, and to a person looking.
import { createServer } from "node:http";
import { readFile } from "node:fs/promises";
import { extname, normalize } from "node:path";
import { fileURLToPath } from "node:url";
import { isStream, loadScenario, now, respond } from "./fixtures.js";

const dist = fileURLToPath(new URL("../dist/", import.meta.url));
// heldClock runs before the app, so "9m ago" reads the same on every render.
const heldClock = `<script>(() => {
  const fixed = Date.parse(${JSON.stringify(now)});
  const RealDate = Date;
  window.Date = class extends RealDate {
    constructor(...args) { super(...(args.length ? args : [fixed])); }
    static now() { return fixed; }
  };
})();</script>`;

const types = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".woff2": "font/woff2", ".woff": "font/woff", ".png": "image/png", ".json": "application/json" };

export function serve({ port, scenario = "factory" }) {
  const fixtures = loadScenario(scenario);
  const server = createServer(async (request, response) => {
    const url = new URL(request.url, "http://localhost");
    if (isStream(url.pathname)) {
      // A stream with nothing to say, ended at once by an end-stream frame (flag 2, message {}).
      // Left open, it would keep the page from ever going network idle for sloplint.
      response.writeHead(200, { "Content-Type": "application/connect+json" });
      response.end(Buffer.from([2, 0, 0, 0, 2, 0x7b, 0x7d]));
      return;
    }
    if (url.pathname.startsWith("/api/")) {
      const chunks = [];
      for await (const chunk of request) chunks.push(chunk);
      const { status, body } = respond(fixtures, request.method, request.url, Buffer.concat(chunks).toString() || undefined);
      response.writeHead(status, { "Content-Type": "application/json" });
      response.end(JSON.stringify(body));
      return;
    }
    const path = normalize(url.pathname === "/" ? "/index.html" : decodeURIComponent(url.pathname));
    try {
      let file = await readFile(dist + path.slice(1));
      if (path === "/index.html") file = file.toString().replace("<head>", `<head>${heldClock}`);
      response.writeHead(200, { "Content-Type": types[extname(path)] || "application/octet-stream" });
      response.end(file);
    } catch {
      response.writeHead(404, { "Content-Type": "text/plain" });
      response.end("not found");
    }
  });
  return new Promise(resolve => server.listen(port, "127.0.0.1", () => resolve(server)));
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  const port = Number(process.env.PORT || 4173);
  await serve({ port, scenario: process.env.E2E_SCENARIO || "factory" });
  console.log(`serving dist/ with the ${process.env.E2E_SCENARIO || "factory"} fixtures on http://127.0.0.1:${port}`);
}
