import { useCallback, useEffect, useRef, useState } from "react";
import type { Setup } from "../gen/jidoka/v1/setup_pb";
import { describeError, setup as setupClient, SignedOutError } from "../client";
import { sentence } from "../settings";

const refreshMillis = 10_000;

// setupOf is the Setup a reply carries. The control plane always sends one, so
// a reply without it is a fault worth showing.
export function setupOf(reply: { setup?: Setup }): Setup {
  if (!reply.setup) throw new Error("The control plane sent no setup.");
  return reply.setup;
}

async function loadSetup(): Promise<Setup> {
  return setupOf(await setupClient.getSetup({}));
}

type UseSetupOptions = {
  initialSetup?: Setup | null;
  onSignedOut?: () => void;
  onChange?: (setup: Setup) => void;
};

// useSetup loads the checklist and the projects. Runners start and the app
// gets installed outside the app, so it checks again every few seconds while
// a page is open, and when the window comes back into focus. handle runs one
// change that answers with the new Setup, and shows what it answers.
export function useSetup({ initialSetup = null, onSignedOut, onChange }: UseSetupOptions) {
  const [setup, setSetup] = useState<Setup | null>(initialSetup);
  const [loadError, setLoadError] = useState("");
  const [actionError, setActionError] = useState("");
  const [busyAction, setBusyAction] = useState("");
  const [refreshing, setRefreshing] = useState(false);
  const [retrying, setRetrying] = useState(false);
  const version = useRef(0);
  const mounted = useRef(true);

  useEffect(() => {
    mounted.current = true;
    return () => { mounted.current = false; };
  }, []);

  useEffect(() => {
    if (initialSetup) setSetup(current => current ?? initialSetup);
  }, [initialSetup]);

  const handle = useCallback(async (action: string, request: () => Promise<Setup>): Promise<boolean> => {
    setBusyAction(action);
    setActionError("");
    try {
      const next = await request();
      version.current += 1;
      setSetup(next);
      setLoadError("");
      setActionError("");
      setRefreshing(false);
      onChange?.(next);
      return true;
    } catch (failure) {
      if (failure instanceof SignedOutError) onSignedOut?.();
      else setActionError(sentence(describeError(failure)));
      return false;
    } finally {
      setBusyAction("");
    }
  }, [onSignedOut, onChange]);

  const retry = useCallback(async () => {
    const requestVersion = version.current;
    setRetrying(true);
    try {
      const next = await loadSetup();
      if (!mounted.current || requestVersion !== version.current) return;
      setSetup(next);
      setLoadError("");
      onChange?.(next);
    } catch (failure) {
      if (!mounted.current || requestVersion !== version.current) return;
      if (failure instanceof SignedOutError) onSignedOut?.();
      else setLoadError(sentence(describeError(failure)));
    } finally {
      if (mounted.current) setRetrying(false);
    }
  }, [onChange, onSignedOut]);

  useEffect(() => {
    let cancelled = false;
    const requestVersion = version.current;
    setRefreshing(true);
    loadSetup()
      .then(next => {
        if (cancelled || requestVersion !== version.current) return;
        setSetup(next);
        setLoadError("");
        onChange?.(next);
      })
      .catch(failure => {
        if (cancelled || requestVersion !== version.current) return;
        if (failure instanceof SignedOutError) onSignedOut?.();
        else setLoadError(sentence(describeError(failure)));
      })
      .finally(() => {
        if (!cancelled && requestVersion === version.current) setRefreshing(false);
      });
    const timer = window.setInterval(refresh, refreshMillis);
    window.addEventListener("focus", refresh);
    return () => {
      cancelled = true;
      window.clearInterval(timer);
      window.removeEventListener("focus", refresh);
    };
    async function refresh() {
      const refreshVersion = version.current;
      try {
        const next = await loadSetup();
        if (cancelled || refreshVersion !== version.current) return;
        setSetup(next);
        setLoadError("");
        onChange?.(next);
      } catch (failure) {
        if (cancelled || refreshVersion !== version.current) return;
        if (failure instanceof SignedOutError) onSignedOut?.();
      }
    }
  }, [onChange, onSignedOut]);
  return { setup, loadError, actionError, busy: Boolean(busyAction), busyAction, refreshing, retrying, retry, handle };
}
