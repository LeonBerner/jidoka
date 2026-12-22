import { defineConfig } from "astro/config";
import siteChecks from "./checks/integration.js";

export default defineConfig({
  site: "https://leonberner.github.io",
  base: "/jidoka",
  trailingSlash: "always",
  integrations: [siteChecks()],
  // The Content Security Policy blocks a file that Vite puts into a page or a style as a `data:` address.
  vite: { build: { assetsInlineLimit: 0 } },
  security: {
    csp: {
      directives: ["default-src 'none'", "img-src 'self'", "font-src 'self'", "base-uri 'none'", "form-action 'none'"],
    },
  },
});
