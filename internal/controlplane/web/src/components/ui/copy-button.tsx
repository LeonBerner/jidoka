import { useEffect, useState } from "react";
import { Check, Copy } from "lucide-react";
import { copyText } from "@/lib/clipboard";
import { IconButton, type IconButtonSize } from "@/components/ui/icon-button";

const settleMillis = 1500;

// CopyButton copies value and says so: its icon and label change to "Copied"
// for a moment, or to "Couldn't copy" when the clipboard refuses, and a polite
// live region says the same to a screen reader.
export function CopyButton({ value, label = "Copy", size = "sm", className }: { value: string; label?: string; size?: IconButtonSize; className?: string }) {
  const [result, setResult] = useState<"" | "copied" | "failed">("");
  useEffect(() => {
    if (!result) return undefined;
    const timer = window.setTimeout(() => setResult(""), settleMillis);
    return () => window.clearTimeout(timer);
  }, [result]);
  async function copy() {
    try {
      await copyText(value);
      setResult("copied");
    } catch {
      setResult("failed");
    }
  }
  const shown = result === "copied" ? "Copied" : result === "failed" ? "Couldn’t copy" : label;
  return <>
    <IconButton label={shown} size={size} onClick={copy} className={className}>
      {result === "copied" ? <Check aria-hidden="true" /> : <Copy aria-hidden="true" />}
    </IconButton>
    <span data-slot="copy-status" role="status" className="sr-only">{result ? shown : ""}</span>
  </>;
}
