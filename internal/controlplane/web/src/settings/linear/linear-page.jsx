import React from "react";
import { ErrorBanner } from "@/components/ui/error-banner";
import { OnOff } from "../facts.jsx";
import { SettingsHead } from "../head.jsx";
import { linearLine } from "../integrations.js";
import { PanelSkeleton } from "../panel-skeleton.jsx";
import { fromRoutes, useResource } from "../use-resource";
import { Intake } from "./intake.jsx";
import { Routing } from "./routing.jsx";
import { TurnOn } from "./turn-on.jsx";

// LinearSkeleton holds the intake facts and the first mapping while the
// control plane answers.
function LinearSkeleton() {
  return <div data-settings-skeleton role="status" aria-busy="true" className="flex flex-col gap-6">
    <span className="sr-only">Loading Linear</span>
    <div className="flex flex-col gap-6" aria-hidden="true">
      <PanelSkeleton title="w-16" rows={[["w-20", "w-64 max-w-full"], ["w-24", "w-48"], ["w-16", "w-16"], ["w-20", "w-20"], ["w-12", "w-24"], ["w-14", "w-56 max-w-full"]]} />
      <PanelSkeleton title="w-20" caption table rows={[["w-1/4", "w-1/4"]]} />
    </div>
  </div>;
}

// LinearPage shows whether Linear issues start jobs, and how: read only, as
// config.yaml and the environment set it.
export function LinearPage({ onSignedOut }) {
  const { data, error, refreshing, retrying, retry } = useResource(fromRoutes(["/api/v1/settings/linear"]), onSignedOut);
  const linear = data?.[0];
  const loading = !linear && !error;
  return <>
    <SettingsHead
      title="Linear"
      sub={linear && linearLine(linear)}
      loading={loading}
      refreshing={Boolean(linear && refreshing)}
      actions={linear && <OnOff on={linear.enabled} />}
    />
    {error && <ErrorBanner message={error} onRetry={retry} retrying={retrying} />}
    {loading && <LinearSkeleton />}
    {linear && !linear.enabled && <TurnOn linear={linear} />}
    {linear?.enabled && <>
      <Intake linear={linear} />
      <Routing linear={linear} />
    </>}
  </>;
}
