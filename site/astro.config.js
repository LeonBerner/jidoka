import sitemap from "@astrojs/sitemap";
import { defineConfig } from "astro/config";
import siteChecks from "./checks/integration.js";
import policyFirst from "./policy.js";

export default defineConfig({
  site: "https://tsune.dev",
  trailingSlash: "always",
  integrations: [sitemap(), policyFirst(), siteChecks()],
  // The Content Security Policy blocks a file that Vite puts into a page or a style as a `data:` address.
  vite: { build: { assetsInlineLimit: 0 } },
  security: {
    csp: {
      directives: [
        "default-src 'none'",
        "img-src 'self'",
        "font-src 'self'",
        // Lighthouse asks for robots.txt under this policy, and scores a blocked request as a broken file.
        "connect-src 'self'",
        "base-uri 'none'",
        "form-action 'none'",
      ],
    },
  },
});
