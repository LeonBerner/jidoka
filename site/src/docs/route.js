import { defineRouteMiddleware } from "@astrojs/starlight/route-data";

/** Marks a guide in the sidebar as the current one on its reference and on "How it works" too. */
export const onRequest = defineRouteMiddleware((context) => {
  const { entry, sidebar } = context.locals.starlightRoute;
  for (const link of sidebar.flatMap(({ entries }) => entries)) {
    link.isCurrent = link.href === entry.data.guide;
  }
});
