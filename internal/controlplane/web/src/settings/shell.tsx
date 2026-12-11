import { useEffect, useRef, type ComponentType } from "react";
import { useQuery } from "@connectrpc/connect-query";
import { Hand } from "lucide-react";
import { cn, focusRing, pressable } from "@/lib/utils";
import { UserRole, type GetMeResponse } from "../gen/jidoka/v1/identity_pb";
import { SetupService } from "../gen/jidoka/v1/setup_pb";
import { settingsHref } from "../routes";
import { resolveSettingsPage, visibleSettingsPages } from "../settings";
import { PipelinesPage } from "./pipelines/pipelines-page";
import { factoryUpdates, missingSteps } from "../setup";
import { AccountPage } from "./account/account-page";
import { GitHubPage } from "./github/github-page";
import { LinearPage } from "./linear/linear-page";
import { OverviewPage } from "./overview";
import { ProjectsPage } from "./projects";
import { TeamPage } from "./team/team-page";
import { TokensPage } from "./tokens/tokens-page";
import { setupOf } from "./use-setup";

// PageProps is what the shell gives a page. A page takes the ones it needs.
type PageProps = {
  me?: GetMeResponse;
};

const pages: Record<string, ComponentType<PageProps>> = {
  overview: OverviewPage,
  projects: ProjectsPage,
  github: GitHubPage,
  linear: LinearPage,
  tokens: TokensPage,
  team: TeamPage,
  pipelines: PipelinesPage,
  account: AccountPage,
};

// A topic is a tab along the top on a phone or a narrow window, with the
// current one ruled in ink, and a row in a side list on a wide one, with the
// current one on the hover ground. Never a hue.
const topic = cn(
  "flex h-(--size-hit-target) shrink-0 items-center gap-2 border-b-2 border-transparent text-base text-text-secondary -mb-px",
  "hover:text-text-primary aria-[current=page]:border-accent aria-[current=page]:font-medium aria-[current=page]:text-text-primary",
  "lg:mb-0 lg:h-(--size-element-md) lg:rounded-element lg:border-b-0 lg:px-2 lg:hover:bg-background-hover lg:aria-[current=page]:bg-background-hover",
  "[&_svg]:size-(--size-icon-sm) [&_svg]:shrink-0",
  pressable,
  focusRing,
);

// Attention marks a topic that waits on a person, in the attention colours,
// with the words for a screen reader. Never a dot.
function Attention({ label }: { label: string }) {
  return <Hand data-settings-attention role="img" aria-label={label} className="text-(--status-attention-fg) lg:ml-auto" />;
}

function SettingsNav({ topics, current, attention }: { topics: [string, string][]; current: string; attention: Record<string, string | false> }) {
  const list = useRef<HTMLDivElement>(null);
  // The current topic scrolls into view now, and again once the web fonts
  // have loaded, since they change how wide every topic before it is.
  useEffect(() => {
    let live = true;
    const reveal = () => live && list.current?.querySelector('[aria-current="page"]')?.scrollIntoView?.({ block: "nearest", inline: "nearest" });
    reveal();
    document.fonts?.ready.then(reveal);
    return () => { live = false; };
  }, [current]);

  return <nav data-settings-nav aria-label="Settings" className="min-w-0 lg:sticky lg:top-6 lg:w-48 lg:shrink-0 lg:self-start">
    <p className="hidden px-2 pb-2 text-xs font-medium text-text-secondary lg:block">Settings</p>
    <div ref={list} className="-mx-4 flex gap-4 overflow-x-auto border-b border-border-subtle px-4 [scrollbar-width:none] md:-mx-8 md:px-8 lg:mx-0 lg:flex-col lg:gap-0 lg:overflow-visible lg:border-b-0 lg:px-0">
      {topics.map(([name, label]) => <a key={name} href={settingsHref(name)} aria-current={name === current ? "page" : undefined} className={topic}>
        {label}
        {attention[name] && <Attention label={attention[name]} />}
      </a>)}
    </div>
  </nav>;
}

// SettingsPage is the Settings area: the topics a role may see, and the page
// the address names, or the role's own default. The shell hands every page
// what it may need, and each takes only what it uses. The nav's marks come from
// the same read of the setup that the pages show.
export function SettingsPage({ page, me, role = UserRole.ADMIN }: { page: string; me?: GetMeResponse; role?: UserRole }) {
  const current = resolveSettingsPage(page, role);
  const Page = pages[current] ?? AccountPage;
  const isAdmin = role === UserRole.ADMIN;
  const setup = useQuery(SetupService.method.getSetup, {}, { enabled: isAdmin, select: setupOf }).data;
  const attention: Record<string, string | false> = {
    overview: isAdmin && missingSteps(setup).length > 0 && "Setup needs attention",
    pipelines: isAdmin && factoryUpdates(setup).length > 0 && "Factory files are out of date",
  };
  const body = <Page key={current} me={me} />;

  return <div className="mx-auto flex min-h-full w-full max-w-(--size-page) min-w-0 flex-col gap-6 bg-background-body px-4 pt-2 pb-12 md:px-8 lg:flex-row lg:pt-6 lg:gap-8">
    <SettingsNav topics={visibleSettingsPages(role)} current={current} attention={attention} />
    <div data-settings-page={current} className="flex min-w-0 max-w-4xl flex-1 flex-col gap-6">{body}</div>
  </div>;
}
