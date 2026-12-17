import { useCallback, useEffect, useRef, useState } from "react";
import type { UserRole } from "../gen/jidoka/v1/identity_pb";

// key is the control that asked, and the rest is what the answer would change:
// the role a member would take, or the forge an account is on.
export type Question = { key: string; role?: UserRole; host?: string };

// useConfirm holds the one question a page is asking in place. Keep, or Escape,
// puts the focus back on the control that asked it; an answered question lets
// the page decide.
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
