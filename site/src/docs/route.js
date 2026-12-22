import { defineRouteMiddleware } from "@astrojs/starlight/route-data";

/** Marks a guide in the sidebar as the current one on its reference and on "How it works" too. */
export const onRequest = defineRouteMiddleware((context) => {
  const { entry, sidebar, toc } = context.locals.starlightRoute;
  for (const link of sidebar.flatMap(({ entries }) => entries)) {
    link.isCurrent = link.href === entry.data.guide;
  }
  const hasOnlyTheTop = toc?.items.length === 1 && toc.items[0].children.length === 0;
  if (hasOnlyTheTop) context.locals.starlightRoute.toc = undefined;
});
