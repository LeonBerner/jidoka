import { useCallback, useEffect, useRef, useState } from "react";
import type { UserRole } from "../gen/jidoka/v1/identity_pb";

// A Question is the one thing a page is asking in place: the key of the
// control that asked it, and what the answer would change, such as the role a
// member would take or the forge an account is on.
export type Question = { key: string; role?: UserRole; host?: string };

// useConfirm holds the one question a page is asking in place, with
// ConfirmInline, and the control that asked it. Keep, or Escape, puts the
// focus back on that control; an answered question lets the page decide.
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

// Confirm is what a page holds to ask in place, and what each table row takes.
export type Confirm = ReturnType<typeof useConfirm>;
