import { useCallback, useEffect, useRef, useState } from "react";
import { api, SignedOutError } from "../api.js";
import { sentence } from "../settings.js";

// resourceCache keeps the last loaded response per API key so switching
// Settings tabs renders immediately while revalidating in the background.
const resourceCache = new Map();
let cacheGeneration = 0;

export function clearSettingsCache() {
  cacheGeneration++;
  resourceCache.clear();
}

// useResource loads what a page shows from one or more API routes.
export function useResource(paths, onSignedOut, { formatError = sentence } = {}) {
  const key = paths.join(" ");
  const [data, setDataState] = useState(() => resourceCache.get(key) ?? null);
  const [error, setError] = useState("");
  const [refreshing, setRefreshing] = useState(false);
  const [retrying, setRetrying] = useState(false);
  const version = useRef(0);
  const mounted = useRef(true);
  const onSignedOutRef = useRef(onSignedOut);
  onSignedOutRef.current = onSignedOut;
  const formatErrorRef = useRef(formatError);
  formatErrorRef.current = formatError;

  useEffect(() => {
    mounted.current = true;
    return () => { mounted.current = false; };
  }, []);

  const setData = useCallback(next => {
    version.current += 1;
    setDataState(prev => {
      const value = typeof next === "function" ? next(prev) : next;
      if (value === null || value === undefined) resourceCache.delete(key);
      else resourceCache.set(key, value);
      return value;
    });
    setRefreshing(false);
  }, [key]);

  const fetchAll = useCallback(async ({ manual = false, bumpVersion = false } = {}) => {
    const generation = cacheGeneration;
    if (bumpVersion) version.current += 1;
    const requestVersion = version.current;
    if (manual) setRetrying(true);
    else setRefreshing(true);
    try {
      const found = await Promise.all(key.split(" ").map(path => api(path)));
      if (!mounted.current || generation !== cacheGeneration || requestVersion !== version.current) return;
      resourceCache.set(key, found);
      setDataState(found);
      setError("");
    } catch (failure) {
      if (!mounted.current || generation !== cacheGeneration || requestVersion !== version.current) return;
      if (failure instanceof SignedOutError) onSignedOutRef.current?.();
      else setError(formatErrorRef.current(failure.message));
    } finally {
      if (manual && mounted.current) setRetrying(false);
      else if (mounted.current && generation === cacheGeneration && requestVersion === version.current) setRefreshing(false);
    }
  }, [key]);

  useEffect(() => {
    fetchAll();
  }, [fetchAll]);

  const retry = useCallback(() => fetchAll({ manual: true }), [fetchAll]);
  const reload = useCallback(() => fetchAll({ manual: false, bumpVersion: true }), [fetchAll]);

  return { data, error, refreshing, retrying, retry, reload, setData };
}
