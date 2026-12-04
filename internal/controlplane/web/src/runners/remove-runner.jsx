import { useEffect, useRef, useState } from "react";
import { api, SignedOutError } from "../api.js";

// useRemoval asks before it forgets a runner, since the fleet shows it again
// only once it asks for work. Keep, or Escape, puts focus back on Remove.
export function useRemoval(runner, { onRemoved, onSignedOut }) {
  const [confirming, setConfirming] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const trigger = useRef(null);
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
      await api(`/api/v1/runners/${encodeURIComponent(runner.name)}`, { method: "DELETE" });
      setConfirming(false);
      await onRemoved?.();
    } catch (failure) {
      if (failure instanceof SignedOutError) onSignedOut?.();
      else setError(failure.message);
    } finally {
      setBusy(false);
    }
  }

  return { confirming, busy, error, trigger, ask, keep, remove };
}
