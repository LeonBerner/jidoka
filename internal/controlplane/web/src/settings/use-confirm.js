import { useCallback, useEffect, useRef, useState } from "react";

// useConfirm holds the one question a page is asking in place, with
// ConfirmInline, and the control that asked it. Keep, or Escape, puts the
// focus back on that control; an answered question lets the page decide.
export function useConfirm() {
  const [asking, setAsking] = useState(null);
  const triggers = useRef(new Map());
  const returnTo = useRef(null);

  useEffect(() => {
    if (asking || !returnTo.current) return;
    triggers.current.get(returnTo.current)?.focus();
    returnTo.current = null;
  }, [asking]);

  const trigger = useCallback(key => element => {
    if (element) triggers.current.set(key, element);
    else triggers.current.delete(key);
  }, []);
  const ask = useCallback((key, detail = {}) => setAsking({ key, ...detail }), []);
  const keep = useCallback(() => setAsking(current => {
    returnTo.current = current?.key || null;
    return null;
  }), []);
  const close = useCallback(() => setAsking(null), []);

  return { asking, ask, keep, close, trigger };
}
