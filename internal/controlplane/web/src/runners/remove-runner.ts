import { useEffect, useRef, useState } from "react";
import { RunnerService, type Runner } from "@/gen/jidoka/v1/runners_pb";
import { errorText, useWrite } from "../query";

export function useRemoval(runner: Runner) {
  const [confirming, setConfirming] = useState(false);
  const [error, setError] = useState("");
  const removeRunner = useWrite(RunnerService.method.removeRunner);
  const trigger = useRef<HTMLButtonElement>(null);
  const reopened = useRef(false);

  useEffect(() => {
    if (!confirming && reopened.current) trigger.current?.focus();
  }, [confirming]);

  function ask() {
    setError("");
    setConfirming(true);
  }

  function keep() {
    setError("");
    reopened.current = true;
    setConfirming(false);
  }

  async function remove() {
    setError("");
    try {
      await removeRunner.mutateAsync({ name: runner.name });
      setConfirming(false);
    } catch (failure) {
      setError(errorText(failure));
    }
  }

  return { confirming, busy: removeRunner.isPending, error, trigger, ask, keep, remove };
}
