import { useCallback, useEffect, useRef, useState } from "react";
import { api } from "../api.js";
import type { Runner } from "@/gen/jidoka/v1/runners_pb";
import { runners as runnersClient, SignedOutError } from "../client";
import type { PipelineSpec } from "../new-job";

// RunOptions is what the New job form chooses from.
export type RunOptions = {
  pipelines: PipelineSpec[];
  defaultPipeline?: string;
  repositories: string[];
  runners: Runner[];
  runnersLoaded: boolean;
};

// useRunOptions loads what the New job form chooses from: the pipelines, the
// connected repositories, and the runners, which say which harnesses are
// online. Runners are a nicety: when they fail to load, the form still opens
// and only the "no runners online" notice is left out.
export function useRunOptions(onSignedOut?: () => void) {
  const [options, setOptions] = useState<RunOptions | null>(null);
  const [loadError, setLoadError] = useState("");
  const [retrying, setRetrying] = useState(false);
  const loadSeq = useRef(0);
  const mounted = useRef(true);
  useEffect(() => () => { mounted.current = false; }, []);

  const load = useCallback(async () => {
    const seq = ++loadSeq.current;
    const loadRunners = runnersClient.listRunners({})
      .then(reply => ({ loaded: true, runners: reply.runners }))
      .catch(failure => {
        if (failure instanceof SignedOutError) throw failure;
        return { loaded: false, runners: [] as Runner[] };
      });
    try {
      const [pipelinesRes, repositories, runners] = await Promise.all([api("/api/v1/pipelines"), api("/api/v1/repositories"), loadRunners]);
      if (!mounted.current || seq !== loadSeq.current) return;
      setOptions({
        pipelines: pipelinesRes.pipelines || pipelinesRes.presets || [],
        defaultPipeline: pipelinesRes.default,
        repositories: repositories.repositories || [],
        runners: runners.runners,
        runnersLoaded: runners.loaded,
      });
      setLoadError("");
    } catch (failure) {
      if (!mounted.current || seq !== loadSeq.current) return;
      if (failure instanceof SignedOutError) onSignedOut?.();
      else setLoadError(failure instanceof Error ? failure.message : String(failure));
    }
  }, [onSignedOut]);

  useEffect(() => {
    load();
    return () => { loadSeq.current += 1; };
  }, [load]);

  const retry = useCallback(async () => {
    setRetrying(true);
    try {
      await load();
    } finally {
      if (mounted.current) setRetrying(false);
    }
  }, [load]);

  return { options, loadError, retrying, retry };
}
