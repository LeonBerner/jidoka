import { useQuery } from "@connectrpc/connect-query";
import { ExternalLink } from "lucide-react";
import { Badge, StatusBadge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { ErrorBanner } from "@/components/ui/error-banner";
import { Skeleton } from "@/components/ui/skeleton";
import { cardGrid, cn } from "@/lib/utils";
import { TokenService } from "../gen/jidoka/v1/tokens_pb";
import { errorText, useRetry, useRevalidating } from "../query";
import { sentence } from "../settings";
import { SettingsHead } from "./head";
import { integrations, integrationsLine, type Integration, type IntegrationState } from "./integrations";
import { useSetup } from "./use-setup";

const card = "flex min-w-0 flex-col gap-3 rounded-container border border-border-subtle bg-background-surface p-4";

// Standing is how an integration stands, as a badge: connected and a problem
// are states, and one that is not set up is neutral, since nothing is wrong.
function Standing({ state }: { state: IntegrationState }) {
  if (state === "connected") return <StatusBadge state="done">Connected</StatusBadge>;
  if (state === "problem") return <StatusBadge state="attention">Needs you</StatusBadge>;
  return <Badge>Not set up</Badge>;
}

// IntegrationCard is one integration: its initial, name and kind, how it
// stands, what it does and what Jidoka found, then Manage, or Turn on when it
// is not set up. A guide opens in a new tab.
function IntegrationCard({ integration }: { integration: Integration }) {
  const { name, kind, does, state, detail, href } = integration;
  const external = href.startsWith("https://");
  const action = state === "off" ? "Turn on" : "Manage";
  return <li data-integration={name} data-state={state} className={card}>
    <div className="flex min-w-0 items-center gap-3">
      <span aria-hidden="true" className="flex size-(--size-element-sm) shrink-0 items-center justify-center rounded-element border border-border-subtle bg-background-hover text-sm font-medium text-text-secondary">{name[0]}</span>
      <div className="flex min-w-0 flex-col">
        <h2 className="truncate text-base font-medium text-text-primary">{name}</h2>
        <p className="text-xs text-text-tertiary">{kind}</p>
      </div>
      <span className="ml-auto"><Standing state={state} /></span>
    </div>
    <p className="text-sm text-pretty text-text-secondary">{does}</p>
    {detail && <p data-integration-detail className={cn("text-sm text-pretty break-words", state === "problem" ? "text-text-primary" : "text-text-secondary")}>{detail}</p>}
    <div className="mt-auto pt-1">
      <Button asChild size="sm">
        <a href={href} target={external ? "_blank" : undefined} rel={external ? "noreferrer" : undefined}>
          {action}
          <span className="sr-only"> {name}{external && " (opens in a new tab)"}</span>
          {external && <ExternalLink aria-hidden="true" />}
        </a>
      </Button>
    </div>
  </li>;
}

function IntegrationsSkeleton() {
  return <div data-settings-skeleton role="status" aria-busy="true">
    <span className="sr-only">Loading integrations</span>
    <div aria-hidden="true" className={cardGrid}>
      {["w-16", "w-20", "w-14", "w-12", "w-28"].map((name, index) => <div key={index} data-skeleton-card className={card}>
        <div className="flex items-center gap-3">
          <Skeleton className="size-(--size-element-sm)" />
          <div className="flex flex-col gap-1"><Skeleton className={name} /><Skeleton className="h-3 w-24" /></div>
          <Skeleton className="ml-auto h-5 w-20" />
        </div>
        <Skeleton className="w-full" />
        <Skeleton className="w-2/3" />
        <Skeleton className="h-(--size-element-sm) w-20" />
      </div>)}
    </div>
  </div>;
}

// IntegrationsPage is a card per integration: where jobs come from, where
// pull requests go, and what else Jidoka talks to. It reads the setup checks
// and the tokens, which say how each stands.
export function IntegrationsPage() {
  const { setup, loadError, refreshing, retrying, retry } = useSetup();
  const tokens = useQuery(TokenService.method.listTokens, {}, { select: reply => reply.tokens });
  const tokensRetry = useRetry(tokens.refetch);
  const tokensRefreshing = useRevalidating(tokens.isFetching);
  const error = loadError || sentence(errorText(tokens.error));
  const cards = setup && tokens.data ? integrations({ checks: setup.checks, tokens: tokens.data }) : null;
  const loading = !cards && !error;
  return <>
    <SettingsHead title="Integrations" sub={cards && integrationsLine(cards)} loading={loading} refreshing={Boolean(cards && (refreshing || tokensRefreshing))} />
    {error && <ErrorBanner message={error} onRetry={() => { retry(); tokensRetry.retry(); }} retrying={retrying || tokensRetry.retrying} />}
    {loading && <IntegrationsSkeleton />}
    {cards && <ul aria-label="Integrations" className={cardGrid}>
      {cards.map(integration => <IntegrationCard key={integration.name} integration={integration} />)}
    </ul>}
  </>;
}
