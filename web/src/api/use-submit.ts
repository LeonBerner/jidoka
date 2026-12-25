import { useEffect, useRef } from "react";
import { useAction } from "./query";

// If the dialog went away while the request was out, done never runs. So a run
// that starts late does not pull the person back from wherever they went.
export function useSubmit() {
  const { busy, error, run } = useAction();
  const mounted = useRef(true);
  useEffect(() => {
    mounted.current = true;
    return () => { mounted.current = false; };
  }, []);
  function submit<Result>(request: () => Promise<Result>, done: (result: Result) => void) {
    return run("submit", async () => {
      const result = await request();
      if (mounted.current) done(result);
    });
  }
  return { pending: busy !== null, error, submit };
}
