import React, { useState } from "react";
import { Download, LoaderCircle } from "lucide-react";
import { Button } from "@/components/ui/button";
import { describeError, runs, SignedOutError } from "../client";

// savePatch hands the browser the patch as a file to save.
function savePatch(patch: Uint8Array, fileName: string) {
  const url = URL.createObjectURL(new Blob([patch.slice()], { type: "text/x-patch" }));
  const link = document.createElement("a");
  link.href = url;
  link.download = fileName;
  document.body.append(link);
  link.click();
  link.remove();
  URL.revokeObjectURL(url);
}

// PatchDownload saves the change a run could not push as a patch file. The
// control plane builds the patch when asked, so it is a call, not a link.
export function PatchDownload({ runId, onSignedOut }: { runId: string; onSignedOut?: () => void }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  async function download() {
    setBusy(true);
    setError("");
    try {
      const { patch, fileName } = await runs.getRunPatch({ runId });
      savePatch(patch, fileName);
    } catch (failure) {
      if (failure instanceof SignedOutError) onSignedOut?.();
      else setError(describeError(failure));
    } finally {
      setBusy(false);
    }
  }

  return <>
    <Button variant="secondary" size="sm" onClick={download} disabled={busy} aria-busy={busy || undefined}>
      {busy ? <LoaderCircle className="motion-safe:animate-spin-running" aria-hidden="true" /> : <Download aria-hidden="true" />}
      Download the change as a patch
    </Button>
    {error && <span role="alert" className="text-(--status-stopped-fg)">{error}</span>}
  </>;
}
