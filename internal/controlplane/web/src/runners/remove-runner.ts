import { useEffect, useRef, useState } from "react";
import type { Runner } from "@/gen/jidoka/v1/runners_pb";
import { describeError, runners, SignedOutError } from "../client";

// useRemoval asks before it forgets a runner, since the fleet shows it again
// only once it asks for work. Keep, or Escape, puts focus back on Remove.
export function useRemoval(runner: Runner, { onRemoved, onSignedOut }: { onRemoved?: () => Promise<void> | void; onSignedOut?: () => void }) {
  const [confirming, setConfirming] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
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
    setBusy(true);
    setError("");
    try {
      await runners.removeRunner({ name: runner.name });
      setConfirming(false);
      await onRemoved?.();
    } catch (failure) {
      if (failure instanceof SignedOutError) onSignedOut?.();
      else setError(describeError(failure));
    } finally {
      setBusy(false);
    }
  }

  return { confirming, busy, error, trigger, ask, keep, remove };
}
