import { ErrorBanner } from "@/components/ui/error-banner";
import { setup as setupClient } from "../../client";
import type { GetLinearSettingsResponse } from "../../gen/jidoka/v1/setup_pb";
import { OnOff } from "../facts";
import { SettingsHead } from "../head";
import { linearLine } from "../integrations";
import { PanelSkeleton } from "../panel-skeleton";
import { useResource, type Resource } from "../use-resource";
import { Intake } from "./intake";
import { Routing } from "./routing";
import { TurnOn } from "./turn-on";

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

const linearSettings: Resource<GetLinearSettingsResponse> = {
  key: "GetLinearSettings",
  load: () => setupClient.getLinearSettings({}),
};

// LinearPage shows whether Linear issues start jobs, and how: read only, as
// config.yaml and the environment set it.
export function LinearPage({ onSignedOut }: { onSignedOut?: () => void }) {
  const { data: linear, error, refreshing, retrying, retry } = useResource(linearSettings, onSignedOut);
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
