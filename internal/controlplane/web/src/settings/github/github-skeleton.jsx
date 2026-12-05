import React from "react";
import { PanelSkeleton } from "../panel-skeleton.jsx";

// GitHubSkeleton holds the GitHub page's three panels while GitHub answers.
export function GitHubSkeleton() {
  return <div data-settings-skeleton role="status" aria-busy="true" className="flex flex-col gap-6">
    <span className="sr-only">Asking GitHub</span>
    <div className="flex flex-col gap-6" aria-hidden="true">
      <PanelSkeleton title="w-24" rows={[["w-16", "w-32"], ["w-24", "w-40"], ["w-20", "w-16"]]} />
      <PanelSkeleton title="w-28" badge caption />
      <PanelSkeleton title="w-32" caption table rows={[["w-1/3", "h-5 w-24"], ["w-1/4", "h-5 w-24"]]} />
    </div>
  </div>;
}
