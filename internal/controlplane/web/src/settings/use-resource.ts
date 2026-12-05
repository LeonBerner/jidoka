import { useCallback, useEffect, useRef, useState } from "react";
import { api } from "../api.js";
import { describeError, SignedOutError } from "../client";
import { sentence } from "../settings.js";

// A Resource is what a Settings page shows and how to load it. key names it,
// so the last response is cached under it, and load fetches the whole of it.
export type Resource<T> = { key: string; load: () => Promise<T> };

// fromRoutes is the Resource for routes of the REST API, which answers with
// one JSON body per route. A route that has moved to the generated client is a
// Resource of its own.
export function fromRoutes(routes: string[]): Resource<any[]> {
  return { key: routes.join(" "), load: () => Promise.all(routes.map(route => api(route))) };
}

// resourceCache keeps the last loaded response per resource so switching
// Settings tabs renders immediately while revalidating in the background.
const resourceCache = new Map<string, unknown>();
let cacheGeneration = 0;

export function clearSettingsCache() {
  cacheGeneration++;
  resourceCache.clear();
}

// useResource loads what a page shows.
export function useResource<T>(resource: Resource<T>, onSignedOut?: () => void, { formatError = sentence }: { formatError?: (message: string) => string } = {}) {
  const { key } = resource;
  const [data, setDataState] = useState<T | null>(() => (resourceCache.get(key) as T | undefined) ?? null);
  const [error, setError] = useState("");
  const [refreshing, setRefreshing] = useState(false);
  const [retrying, setRetrying] = useState(false);
  const version = useRef(0);
  const mounted = useRef(true);
  const loadRef = useRef(resource.load);
  loadRef.current = resource.load;
  const onSignedOutRef = useRef(onSignedOut);
  onSignedOutRef.current = onSignedOut;
  const formatErrorRef = useRef(formatError);
  formatErrorRef.current = formatError;

  useEffect(() => {
    mounted.current = true;
    return () => { mounted.current = false; };
  }, []);

  const setData = useCallback((next: T | null | ((previous: T | null) => T | null)) => {
    version.current += 1;
    setDataState(previous => {
      const value = typeof next === "function" ? (next as (previous: T | null) => T | null)(previous) : next;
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
      const found = await loadRef.current();
      if (!mounted.current || generation !== cacheGeneration || requestVersion !== version.current) return;
      resourceCache.set(key, found);
      setDataState(found);
      setError("");
    } catch (failure) {
      if (!mounted.current || generation !== cacheGeneration || requestVersion !== version.current) return;
      if (failure instanceof SignedOutError) onSignedOutRef.current?.();
      else setError(formatErrorRef.current(describeError(failure)));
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
