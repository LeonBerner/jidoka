import { expect, test } from "vitest";
import { createStatusLoader, type StatusResult } from "./status-loader";
import { deferred } from "./test-dom";

test("an older success cannot replace a newer request failure", async () => {
  const first = deferred<{ tickets: never[] }>();
  const second = deferred<{ tickets: never[] }>();
  const requests = [first.promise, second.promise];
  const applied: StatusResult<{ tickets: never[] }>[] = [];
  const loader = createStatusLoader<{ tickets: never[] }>({ request: () => requests.shift() ?? Promise.reject(new Error("no request left")), apply: (result) => applied.push(result) });

  const olderRefresh = loader.refresh();
  const newerRefresh = loader.refresh();
  second.reject(new Error("newer request failed"));
  await newerRefresh;
  first.resolve({ tickets: [] });
  await olderRefresh;

  expect(applied).toStrictEqual([{ kind: "error", message: "newer request failed" }]);
});
