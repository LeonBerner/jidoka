import React, { useState } from "react";
import { useMutation } from "@connectrpc/connect-query";
import { Download, LoaderCircle } from "lucide-react";
import { Button } from "@/components/ui/button";
import { RunService } from "@/gen/jidoka/v1/runs_pb";
import { errorText } from "../query";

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
// control plane builds the patch when asked, so it is a call, not a link. It is
// asked for on a click and handed to the browser, not cached, so it is a
// mutation and not a query.
export function PatchDownload({ runId }: { runId: string }) {
  const getPatch = useMutation(RunService.method.getRunPatch);
  const [error, setError] = useState("");
  const busy = getPatch.isPending;

  async function download() {
    setError("");
    try {
      const { patch, fileName } = await getPatch.mutateAsync({ runId });
      savePatch(patch, fileName);
    } catch (failure) {
      setError(errorText(failure));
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
