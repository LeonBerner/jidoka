import { Component, lazy, useEffect, type ComponentType, type ReactNode } from "react";
import { useQueryClient, type QueryClient } from "@tanstack/react-query";
import { ErrorBanner } from "@/components/ui/error-banner";

class PageNotLoaded extends Error {}

const pageLoads: (() => Promise<unknown>)[] = [];

export function lazyPage<Props extends object>(load: () => Promise<ComponentType<Props>>) {
  pageLoads.push(load);
  return lazy(async () => ({
    default: await load().catch((cause: unknown) => { throw new PageNotLoaded("a page did not load", { cause }); }),
  }));
}

function readsDone(client: QueryClient): Promise<void> {
  return new Promise(resolve => {
    const check = () => {
      if (client.isFetching()) return;
      stop();
      resolve();
    };
    const stop = client.getQueryCache().subscribe(check);
    check();
  });
}

// Safari has no requestIdleCallback.
const idle = () => new Promise<void>(resolve => {
  if ("requestIdleCallback" in window) window.requestIdleCallback(() => resolve());
  else setTimeout(resolve, 200);
});

const savesData = () => Boolean((navigator as Navigator & { connection?: { saveData?: boolean } }).connection?.saveData);

export async function loadPagesEarly(client: QueryClient, closed?: AbortSignal): Promise<void> {
  if (savesData()) return;
  for (const load of pageLoads) {
    do {
      await readsDone(client);
      if (closed?.aborted) return;
      await idle();
      if (closed?.aborted) return;
    } while (client.isFetching());
    await load().catch(() => {});
  }
}

// A deploy removes the files of the old version, so an open tab loads every page early.
export function EarlyPages() {
  const client = useQueryClient();
  useEffect(() => {
    const closed = new AbortController();
    void loadPagesEarly(client, closed.signal);
    return () => closed.abort();
  }, [client]);
  return null;
}

type Props = { route: object; children: ReactNode };
type State = { route: object; error?: unknown };

export class PageBoundary extends Component<Props, State> {
  state: State = { route: this.props.route };
  static getDerivedStateFromProps({ route }: Props, state: State): State | null {
    return route === state.route ? null : { route, error: undefined };
  }
  static getDerivedStateFromError(error: unknown): Partial<State> {
    return { error };
  }
  render() {
    const { error } = this.state;
    if (error === undefined) return this.props.children;
    if (!(error instanceof PageNotLoaded)) throw error;
    return <div className="mx-auto w-full max-w-(--size-page) px-4 pt-6 pb-12 md:px-8">
      <ErrorBanner message="Couldn’t load this page. Jidoka may have a newer version, or your connection dropped. Retry to load it again." onRetry={() => window.location.reload()} />
    </div>;
  }
}
