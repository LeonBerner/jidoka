import { defineConfig } from "vitest/config";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";
import { fileURLToPath, URL } from "node:url";

export default defineConfig({
  plugins: [react(), tailwindcss()],
  build: {
    assetsInlineLimit: 0,
    rolldownOptions: {
      output: {
        // Without the groups, the pages share about 50 files of 1 kB.
        codeSplitting: {
          groups: [
            { name: "app", tags: ["$initial"] },
            { name: "figure-library", test: /[\\/]@lucasmarkes[\\/]hairline[\\/]/ },
            { name: "shared", test: /[\\/]src[\\/]|lucide-react/, minShareCount: 2 },
          ],
        },
      },
    },
  },
  resolve: { alias: { "@": fileURLToPath(new URL("./src", import.meta.url)) } },
  test: {
    environment: "jsdom",
    include: ["src/**/*.test.ts"],
    setupFiles: ["src/testing/setup.ts"],
    restoreMocks: true,
    unstubGlobals: true,
    // The browser gate's fixtures are plain Node modules that locate their JSON
    // with new URL(..., import.meta.url), which Vite would rewrite into an asset
    // URL. Node loads them as they are.
    server: { deps: { external: [/\/e2e\//] } },
    testTimeout: 30_000,
  },
});
