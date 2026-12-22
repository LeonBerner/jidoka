import { docsSchema } from "@astrojs/starlight/schema";
import { defineCollection } from "astro:content";
import { z } from "astro/zod";
import { guidesLoader } from "./docs/loader.js";

const extend = z.object({
  guide: z.string(),
  parts: z.array(z.object({ label: z.string(), href: z.string(), current: z.boolean() })),
});

export const collections = { docs: defineCollection({ loader: guidesLoader(), schema: docsSchema({ extend }) }) };
