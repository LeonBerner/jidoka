// testVite is the Vite server a test loads the app's modules through. A test
// file shares one server, and each call empties its module graph, so every test
// still evaluates the app anew: main.tsx mounts into that test's document, and
// no module cache carries over from the test before. A server per test cost
// ~150ms to start and kept its modules alive until the file ended, which took
// job-page.test.js to 1.7 GB.
import { after } from "node:test";
import { createServer } from "vite";

let server;

after(async () => (await server)?.close());

export async function testVite() {
  server ??= createServer({
    appType: "custom",
    logLevel: "silent",
    // Node runs these modules, so there is no browser bundle to optimize, and
    // nothing to watch.
    optimizeDeps: { noDiscovery: true },
    server: { middlewareMode: true, hmr: false, watch: null },
  });
  const vite = await server;
  vite.moduleGraph.invalidateAll();
  return vite;
}
