import { docsSchema } from "@astrojs/starlight/schema";
import { defineCollection } from "astro:content";
import { z } from "astro/zod";
import { guidesLoader } from "./docs/loader.js";

// Starlight reads this schema for the docs home too, which is not a guide and has none of these.
const extend = z
  .object({
    file: z.string(),
    guide: z.string(),
    address: z.string(),
    part: z.string(),
    group: z.string(),
    label: z.string(),
    summary: z.string(),
    parts: z.array(z.object({ label: z.string(), href: z.string(), current: z.boolean() })),
    sections: z.array(z.object({ heading: z.string(), anchor: z.string(), text: z.string() })),
  })
  .partial();

export const collections = { docs: defineCollection({ loader: guidesLoader(), schema: docsSchema({ extend }) }) };
