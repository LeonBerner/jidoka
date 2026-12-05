export type StatusResult<T> = { kind: "success"; status: T } | { kind: "error"; message: string };

export function createStatusLoader<T>({ request, apply }: {
  request: () => Promise<T>;
  apply: (result: StatusResult<T>) => void;
}) {
  let latestRequest = 0;

  async function refresh() {
    const requestNumber = ++latestRequest;
    try {
      const status = await request();
      if (requestNumber !== latestRequest) return;
      apply({ kind: "success", status });
    } catch (error) {
      if (requestNumber !== latestRequest) return;
      apply({ kind: "error", message: error instanceof Error ? error.message : String(error) });
    }
  }

  return {
    refresh,
    cancel() { latestRequest += 1; },
  };
}
