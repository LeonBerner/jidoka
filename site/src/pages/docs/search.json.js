import { getCollection } from "astro:content";
import { buildIndex } from "../../docs/search.js";

export async function GET() {
  const pages = await getCollection("docs");
  return Response.json(buildIndex(pages.map(({ data }) => data)));
}
