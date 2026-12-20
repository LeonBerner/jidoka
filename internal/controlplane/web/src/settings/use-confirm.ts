import { useCallback, useEffect, useRef, useState } from "react";
import type { UserRole } from "../gen/jidoka/v1/identity_pb";

export type Question = { key: string; role?: UserRole; host?: string };

export function useConfirm() {
  const [asking, setAsking] = useState<Question | null>(null);
  const triggers = useRef(new Map<string, HTMLElement>());
  const returnTo = useRef<string | null>(null);

  useEffect(() => {
    if (asking || !returnTo.current) return;
    triggers.current.get(returnTo.current)?.focus();
    returnTo.current = null;
  }, [asking]);

  const trigger = useCallback((key: string) => (element: HTMLElement | null) => {
    if (element) triggers.current.set(key, element);
    else triggers.current.delete(key);
  }, []);
  const ask = useCallback((key: string, detail: Omit<Question, "key"> = {}) => setAsking({ key, ...detail }), []);
  const keep = useCallback(() => setAsking(current => {
    returnTo.current = current?.key || null;
    return null;
  }), []);
  const close = useCallback(() => setAsking(null), []);

  return { asking, ask, keep, close, trigger };
}

export type Confirm = ReturnType<typeof useConfirm>;
