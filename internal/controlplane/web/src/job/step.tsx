import React, { useEffect, useLayoutEffect, useRef } from "react";
import { CodeBlock } from "@/components/ui/code";
import { Skeleton } from "@/components/ui/skeleton";
import { cn, focusRing } from "@/lib/utils";
import { outputLimit } from "../step-log";

const followSlack = 24;

const well = "flex min-w-0 flex-col gap-1 rounded-container border border-border-subtle bg-background-sunken px-4 py-3";

// StepLog follows new lines while the reader is at its end. So a live step
// streams, and a failed one opens on its last lines. A scroll up stops the
// following until the reader scrolls back down.
export function StepLog({ text, trimmed = false, label }: { text: string; trimmed?: boolean; label: string }) {
  const pane = useRef<HTMLPreElement>(null);
  const lines = useRef<HTMLSpanElement>(null);
  const following = useRef(true);
  // pinnedTop is where the log last pinned itself. Its own scroll event lands
  // a frame later, after a re-wrap possibly grew the log again. So a scroll
  // that ends there is the log's doing and not the reader's.
  const pinnedTop = useRef<number | null>(null);
  const pin = () => {
    const node = pane.current;
    if (!node || !following.current) return;
    node.scrollTop = node.scrollHeight;
    pinnedTop.current = node.scrollTop;
  };
  useLayoutEffect(pin, [text]);
  // Lines re-wrap when the width changes or the mono face arrives, which grows
  // the log without new text. A log that follows stays at its end. The pane
  // stops growing at its cap, so the lines inside it are watched as well.
  useEffect(() => {
    const observer = typeof ResizeObserver === "function" ? new ResizeObserver(pin) : null;
    for (const node of [pane.current, lines.current]) if (node) observer?.observe(node);
    document.fonts?.ready.then(pin);
    document.fonts?.addEventListener?.("loadingdone", pin);
    return () => {
      observer?.disconnect();
      document.fonts?.removeEventListener?.("loadingdone", pin);
    };
  }, []);
  const scrolled = () => {
    const node = pane.current;
    if (!node) return;
    if (node.scrollTop === pinnedTop.current) return pin();
    following.current = node.scrollHeight - node.scrollTop - node.clientHeight < followSlack;
  };
  return <div className={well}>
    {trimmed && <p data-log-trimmed className="text-xs text-text-tertiary">Showing the last {Math.round(outputLimit / 1024)} kB of output</p>}
    <CodeBlock
      ref={pane}
      data-log
      tabIndex={0}
      aria-label={label}
      onScroll={scrolled}
      className={cn("max-h-[70vh] rounded-none border-0 bg-transparent p-0 text-sm text-text-primary", focusRing)}
    >
      <span ref={lines} className="block">{text}</span>
    </CodeBlock>
  </div>;
}

export function LogSkeleton({ label = "Loading step output" }: { label?: string }) {
  return <div data-log-skeleton role="status" aria-busy="true" className={cn(well, "gap-2")}>
    <span className="sr-only">{label}</span>
    {["w-2/3", "w-5/6", "w-1/2"].map(width => <Skeleton key={width} className={cn("h-(--text-xs--line-height)", width)} />)}
  </div>;
}
