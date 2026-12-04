import { useEffect, useState } from "react";
import { Check, Copy } from "lucide-react";
import { copyText } from "@/lib/clipboard";
import { IconButton } from "@/components/ui/icon-button";

const settleMillis = 1500;

// CopyButton copies value and says so: its icon and label change to "Copied"
// for a moment, or to "Couldn't copy" when the clipboard refuses.
export function CopyButton({ value, label = "Copy", size = "sm", className }) {
  const [result, setResult] = useState("");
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
  return <IconButton label={shown} size={size} onClick={copy} className={className}>
    {result === "copied" ? <Check aria-hidden="true" /> : <Copy aria-hidden="true" />}
  </IconButton>;
}
