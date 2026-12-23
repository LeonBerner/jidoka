import sitemap from "@astrojs/sitemap";
import { defineConfig } from "astro/config";
import siteChecks from "./checks/integration.js";
import policyFirst from "./policy.js";
import { docs, starlightReplacements } from "./src/docs/starlight.js";
import systemTheme from "./theme.js";

export default defineConfig({
  site: "https://leonberner.github.io",
  base: "/jidoka",
  trailingSlash: "always",
  integrations: [sitemap(), docs(), policyFirst(), siteChecks()],
  // Starlight turns this on for the whole site when it is not set.
  prefetch: false,
  // The Content Security Policy blocks a file that Vite puts into a page or a style as a `data:` address.
  vite: { plugins: [systemTheme(), starlightReplacements()], build: { assetsInlineLimit: 0 } },
  security: {
    csp: {
      directives: [
        "default-src 'none'",
        "img-src 'self'",
        "media-src 'self'",
        "font-src 'self'",
        // The search loads its index. Lighthouse also asks for robots.txt under this policy, and scores a
        // blocked request as a broken file.
        "connect-src 'self'",
        "base-uri 'none'",
        "form-action 'none'",
      ],
    },
  },
});
