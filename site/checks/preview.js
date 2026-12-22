import { fileURLToPath } from "node:url";
import { preview } from "astro";
import config from "../astro.config.js";

const root = fileURLToPath(new URL("..", import.meta.url));

/** Serves site/dist while `use` runs, and gives it the address of the landing page. */
export async function withPreview(use) {
  const server = await preview({ root, logLevel: "error", server: { host: "127.0.0.1", port: 4175 } });
  try {
    return await use(`http://127.0.0.1:${server.port}${config.base}/`);
  } finally {
    await server.stop();
  }
}
