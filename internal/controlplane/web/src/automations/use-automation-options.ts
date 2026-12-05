import { useCallback, useEffect, useRef, useState } from "react";
import { api } from "../api.js";
import { describeError, pipelines as pipelinesClient, SignedOutError } from "../client";
import type { EditorOptions } from "./automation-form";

// useEditorOptions loads what a dialog offers to choose from: the repositories
// and the pipelines, and which pipeline is the default. A newer request wins
// over an older one, and a dialog that has closed hears nothing.
export function useEditorOptions(onSignedOut?: () => void) {
  const [options, setOptions] = useState<EditorOptions | null>(null);
  const [loadError, setLoadError] = useState("");
  const [retrying, setRetrying] = useState(false);
  const onSignedOutRef = useRef(onSignedOut);
  onSignedOutRef.current = onSignedOut;
  const seqRef = useRef(0);
  const mountedRef = useRef(true);

  const load = useCallback(async () => {
    const seq = ++seqRef.current;
    try {
      const [repos, listed] = await Promise.all([api("/api/v1/repositories"), pipelinesClient.listPipelines({})]);
      if (!mountedRef.current || seq !== seqRef.current) return;
      setOptions({
        repositories: Array.isArray(repos?.repositories) ? repos.repositories : [],
        pipelines: listed.pipelines,
        defaultPipeline: listed.defaultPipeline,
      });
      setLoadError("");
    } catch (failure) {
      if (!mountedRef.current || seq !== seqRef.current) return;
      if (failure instanceof SignedOutError) onSignedOutRef.current?.();
      else setLoadError(describeError(failure));
    }
  }, []);

  useEffect(() => {
    mountedRef.current = true;
    load();
    return () => {
      mountedRef.current = false;
      seqRef.current += 1;
    };
  }, [load]);

  const retry = useCallback(async () => {
    setRetrying(true);
    try {
      await load();
    } finally {
      if (mountedRef.current) setRetrying(false);
    }
  }, [load]);

  return { options, loading: !options && !loadError, loadError, retrying, retry };
}
