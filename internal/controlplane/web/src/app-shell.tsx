import { useEffect, useId, useState, type ReactNode } from "react";
import { Bot, CalendarClock, ChartColumn, ChevronRight, FlaskConical, Hand, House, LoaderCircle, LogOut, PanelLeft, Plus, Rows3, Search, Server, Settings2, Workflow, type LucideIcon } from "lucide-react";
import { Avatar } from "@/components/ui/avatar";
import { Brand } from "@/components/ui/brand";
import { Skeleton } from "@/components/ui/skeleton";
import { Tooltip } from "@/components/ui/tooltip";
import { UserRole } from "@/gen/jidoka/v1/identity_pb";
import { cn, focusRing, pressable } from "@/lib/utils";
import { groupHeadings, navHref, navigation, phoneBarPages, settingsHref, type Crumb, type NavGroup, type NavPage } from "./routes";
import { isSidebarShortcut, shortcutKeys } from "./shortcuts";

const icons: Record<NavPage, LucideIcon> = {
  home: House,
  jobs: Rows3,
  pipelines: Workflow,
  agents: Bot,
  automations: CalendarClock,
  evals: FlaskConical,
  runners: Server,
  insights: ChartColumn,
  settings: Settings2,
};
const labels = Object.fromEntries(navigation.map(item => [item.page, item.label])) as Record<NavPage, string>;
const groups = [...new Set<NavGroup>(navigation.map(item => item.group))].filter(group => group !== "settings");

// pageId names the element the page scrolls in on a desk.
const pageId = "page";

// scrollPageToTop takes the page back to its start: on a desk it scrolls in
// its panel, and on a phone the document scrolls.
export function scrollPageToTop() {
  const page = document.getElementById(pageId);
  if (page) page.scrollTop = 0;
  document.documentElement.scrollTop = 0;
}

const sidebarItem = cn(
  "flex h-(--size-element-md) w-full items-center gap-2 rounded-element px-2 text-left text-base text-text-secondary",
  "hover:bg-background-hover hover:text-text-primary aria-[current=page]:bg-background-hover aria-[current=page]:font-medium aria-[current=page]:text-text-primary",
  "[&_svg]:size-(--size-icon-md) [&_svg]:shrink-0",
  pressable,
  focusRing,
);

const sidebarButton = cn(
  "flex h-(--size-element-md) items-center gap-2 rounded-element border border-border-subtle bg-background-surface px-2 text-base text-text-secondary shadow-(--shadow-low)",
  "hover:border-border-strong hover:text-text-primary",
  "[&_svg]:size-(--size-icon-md) [&_svg]:shrink-0",
  pressable,
  focusRing,
);

const iconLink = cn(
  "inline-flex size-(--size-hit-target) shrink-0 items-center justify-center rounded-element text-text-secondary",
  "hover:bg-background-hover hover:text-text-primary aria-[current=page]:text-text-primary disabled:cursor-not-allowed disabled:text-text-tertiary",
  "[&_svg]:size-(--size-icon-md)",
  pressable,
  focusRing,
);

// SignOut is the sign-out button's state: whether a sign-out is under way, and
// what runs it.
type SignOut = { busy: boolean; run: () => void };

// ShellProps is what the shell's sidebar and bars read. A bar takes only the
// ones it draws.
type ShellProps = {
  active: NavPage;
  role: UserRole;
  inboxCount: number;
  settingsAttention: boolean;
  handle?: string;
  avatar?: string;
  onOpenPalette: () => void;
  signOut: SignOut;
};

// Kbd is a key, as the palette and its trigger show them.
export function Kbd({ children }: { children?: ReactNode }) {
  return <kbd className="inline-flex h-5 min-w-5 items-center justify-center rounded-inner border border-border-subtle bg-background-body px-1 font-sans text-xs text-text-secondary">{children}</kbd>;
}

function Keys({ keys }: { keys: string[] }) {
  return <span className="flex gap-1" aria-hidden="true">{keys.map(key => <Kbd key={key}>{key}</Kbd>)}</span>;
}

// InboxCount is how many things wait on the person: a number in the attention
// colours beside the word Home, whose link says what it counts.
function InboxCount({ count, className }: { count: number; className?: string }) {
  if (!count) return null;
  return <span data-inbox-count aria-hidden="true" className={cn("inline-flex h-4 min-w-4 items-center justify-center rounded-inner bg-(--status-attention-tint) px-1 text-xs font-medium tabular-nums text-(--status-attention-fg)", className)}>{count}</span>;
}

function navLabel(page: NavPage, inboxCount: number): string | undefined {
  if (page !== "home" || !inboxCount) return undefined;
  return `${labels[page]}, ${inboxCount} waiting on you`;
}

function SettingsAttention() {
  return <Hand data-settings-attention className="ml-auto text-(--status-attention-fg)" aria-label="Settings need attention" role="img" />;
}

function NavLink({ page, active, role, inboxCount, settingsAttention }: Pick<ShellProps, "active" | "role" | "inboxCount" | "settingsAttention"> & { page: NavPage }) {
  const Icon = icons[page];
  return <a href={navHref(page, role)} aria-current={active === page ? "page" : undefined} aria-label={navLabel(page, inboxCount)} className={sidebarItem}>
    <Icon aria-hidden="true" />
    <span className="flex-1">{labels[page]}</span>
    {page === "home" && <InboxCount count={inboxCount} />}
    {page === "settings" && settingsAttention && <SettingsAttention />}
  </a>;
}

function NavGroupList({ group, ...link }: Pick<ShellProps, "active" | "role" | "inboxCount" | "settingsAttention"> & { group: NavGroup }) {
  const headingId = useId();
  const heading = groupHeadings[group];
  return <div className="flex flex-col">
    {heading && <div id={headingId} className="px-2 pt-4 pb-2 text-xs text-text-tertiary">{heading}</div>}
    <ul aria-labelledby={heading ? headingId : undefined} className="flex flex-col gap-1">
      {navigation.filter(item => item.group === group).map(({ page }) => <li key={page}><NavLink page={page} {...link} /></li>)}
    </ul>
  </div>;
}

// SearchButton opens the palette. Beside New job it is the icon and its keys;
// alone, for a viewer, it takes the row and says Search.
function SearchButton({ alone, onOpenPalette }: { alone: boolean; onOpenPalette: () => void }) {
  const keys = <Keys keys={shortcutKeys("palette")} />;
  if (alone) return <button type="button" onClick={onOpenPalette} aria-keyshortcuts="Meta+K Control+K" className={cn(sidebarButton, "flex-1")}>
    <Search aria-hidden="true" />
    <span className="flex-1 text-left">Search</span>
    {keys}
  </button>;
  return <Tooltip content="Search">
    <button type="button" onClick={onOpenPalette} aria-label="Search" aria-keyshortcuts="Meta+K Control+K" className={sidebarButton}>
      <Search aria-hidden="true" />
      {keys}
    </button>
  </Tooltip>;
}

// Sidebar is the desktop shell: the workspace, New job and the palette, the
// pages in their groups, then Settings, who is signed in, and Sign out.
function Sidebar({ active, role, inboxCount, settingsAttention, handle, avatar, onOpenPalette, signOut }: ShellProps) {
  const canStart = role !== UserRole.VIEWER;
  const link = { active, role, inboxCount, settingsAttention };
  return <aside data-sidebar className="hidden w-64 shrink-0 flex-col gap-4 overflow-y-auto px-3 pt-2 pb-3 md:flex">
    <a href={navHref("home", role)} className={cn("flex h-(--size-element-md) items-center self-start rounded-element px-2 text-text-primary hover:bg-background-hover", pressable, focusRing)}>
      <Brand />
    </a>
    <div className="flex gap-2">
      {canStart && <a href="#/new" aria-keyshortcuts="n" className={cn(sidebarButton, "flex-1 text-text-primary")}>
        <Plus aria-hidden="true" />
        <span className="flex-1 whitespace-nowrap">New job</span>
        <Keys keys={shortcutKeys("new-job")} />
      </a>}
      <SearchButton alone={!canStart} onOpenPalette={onOpenPalette} />
    </div>
    <nav aria-label="Primary" className="flex flex-1 flex-col">
      {groups.map(group => <NavGroupList key={group} group={group} {...link} />)}
      <ul className="mt-auto flex flex-col gap-1 border-t border-border-subtle pt-3">
        <li><NavLink page="settings" {...link} /></li>
      </ul>
    </nav>
    <div className="flex flex-col gap-1">
      {handle && <a href={settingsHref("account")} data-sidebar-user className={cn(sidebarItem, "h-(--size-row-default)")}>
        <Avatar src={avatar} name={handle} />
        <span className="min-w-0 flex-1 truncate font-medium text-text-primary">{handle}</span>
        <span className="text-xs text-text-tertiary">{UserRole[role]?.toLowerCase()}</span>
      </a>}
      <SignOutButton className={sidebarItem} signOut={signOut} withLabel />
    </div>
  </aside>;
}

function SignOutButton({ className, signOut, withLabel = false }: { className: string; signOut: SignOut; withLabel?: boolean }) {
  const { busy, run } = signOut;
  const label = busy ? "Signing out" : "Sign out";
  const button = <button type="button" className={className} onClick={run} disabled={busy} aria-busy={busy || undefined} aria-label={withLabel ? undefined : label}>
    {busy ? <LoaderCircle className="motion-safe:animate-spin-running" aria-hidden="true" /> : <LogOut aria-hidden="true" />}
    {withLabel && <span>{label}</span>}
  </button>;
  return withLabel ? button : <Tooltip content={label}>{button}</Tooltip>;
}

// Breadcrumbs is the trail to the page, its last step the page itself.
function Breadcrumbs({ crumbs }: { crumbs: Crumb[] }) {
  return <nav aria-label="Breadcrumb" className="min-w-0">
    <ol className="flex min-w-0 items-center gap-1 text-sm text-text-secondary">
      {crumbs.map((crumb, index) => {
        const page = index === crumbs.length - 1;
        return <li key={index} className={cn("flex items-center gap-1", page ? "min-w-0" : "shrink-0")}>
          {index > 0 && <ChevronRight aria-hidden="true" className="size-(--size-icon-sm) shrink-0 text-text-tertiary" />}
          {page
            ? <span aria-current="page" className="truncate font-medium text-text-primary">{crumb.label}</span>
            : crumb.href
              ? <a href={crumb.href} className={cn("rounded-inner hover:text-text-primary", focusRing)}>{crumb.label}</a>
              : <span>{crumb.label}</span>}
        </li>;
      })}
    </ol>
  </nav>;
}

// TopStrip runs over the page on a desk: the sidebar's toggle, then the trail
// to the page.
function TopStrip({ crumbs, sidebarOpen, onToggleSidebar }: { crumbs: Crumb[]; sidebarOpen: boolean; onToggleSidebar: () => void }) {
  const label = sidebarOpen ? "Hide sidebar" : "Show sidebar";
  return <header data-top-strip className="hidden h-12 shrink-0 items-center gap-2 md:flex">
    <Tooltip content={<span className="flex items-center gap-2">{label}<Keys keys={shortcutKeys("sidebar")} /></span>}>
      <button type="button" onClick={onToggleSidebar} aria-label={label} aria-keyshortcuts="[" className={cn(
        "inline-flex size-(--size-element-sm) shrink-0 items-center justify-center rounded-element text-text-secondary hover:bg-background-hover hover:text-text-primary",
        "[&_svg]:size-(--size-icon-md)",
        pressable,
        focusRing,
      )}>
        <PanelLeft aria-hidden="true" />
      </button>
    </Tooltip>
    <Breadcrumbs crumbs={crumbs} />
  </header>;
}

// PhoneTopBar holds what a phone's bottom bar has no room for: the palette,
// Settings and Sign out.
function PhoneTopBar({ active, role, settingsAttention, onOpenPalette, signOut }: Omit<ShellProps, "inboxCount" | "handle" | "avatar">) {
  return <header className="z-30 flex h-(--size-row-touch) max-md:sticky max-md:top-0 items-center gap-1 border-b border-border-subtle bg-background-sunken px-2 md:hidden">
    <a href={navHref("home", role)} className={cn("mr-auto flex h-(--size-hit-target) items-center rounded-element px-2 text-text-primary", focusRing)}>
      <Brand />
    </a>
    <Tooltip content="Search">
      <button type="button" className={iconLink} onClick={onOpenPalette} aria-label="Search" aria-keyshortcuts="Meta+K Control+K"><Search aria-hidden="true" /></button>
    </Tooltip>
    <Tooltip content={settingsAttention ? "Settings need attention" : "Settings"}>
      <a href={navHref("settings", role)} className={cn(iconLink, "relative")} aria-current={active === "settings" ? "page" : undefined} aria-label={settingsAttention ? "Settings need attention" : "Settings"}>
        <Settings2 aria-hidden="true" />
        {settingsAttention && <Hand data-settings-attention aria-hidden="true" className="absolute top-2 right-2 size-(--size-icon-sm)! text-(--status-attention-fg)" />}
      </a>
    </Tooltip>
    <SignOutButton className={iconLink} signOut={signOut} />
  </header>;
}

// PhoneBar is the phone's primary nav: five pages along the bottom.
function PhoneBar({ active, role, inboxCount }: Pick<ShellProps, "active" | "role" | "inboxCount">) {
  return <nav aria-label="Primary" className="fixed inset-x-0 bottom-0 z-40 border-t border-border-subtle bg-background-sunken pb-[env(safe-area-inset-bottom)] md:hidden">
    <ul className="grid grid-cols-5">
      {phoneBarPages.map(page => {
        const Icon = icons[page];
        return <li key={page}>
          <a href={navHref(page, role)} aria-current={active === page ? "page" : undefined} aria-label={navLabel(page, inboxCount)} className={cn(
            "relative flex h-(--size-row-touch) flex-col items-center justify-center gap-1 text-xs text-text-secondary",
            "hover:text-text-primary aria-[current=page]:font-medium aria-[current=page]:text-text-primary",
            "aria-[current=page]:before:absolute aria-[current=page]:before:inset-x-4 aria-[current=page]:before:top-0 aria-[current=page]:before:h-0.5 aria-[current=page]:before:bg-text-primary",
            "[&_svg]:size-(--size-icon-md)",
            focusRing,
          )}>
            <Icon aria-hidden="true" />
            <span>{labels[page]}</span>
            {page === "home" && <InboxCount count={inboxCount} className="absolute top-1 left-[calc(50%+var(--spacing-1))]" />}
          </a>
        </li>;
      })}
    </ul>
  </nav>;
}

// phoneBarSpace keeps the end of a page clear of the phone bar.
const phoneBarSpace = "pb-[calc(var(--size-row-touch)+1px+env(safe-area-inset-bottom))] md:pb-0";

// frame is the shell on the recessed ground. On a desk it holds still at the
// height of the window, and the page scrolls in its panel; on a phone the
// document scrolls between the two bars.
const frame = "flex min-h-dvh flex-col bg-background-sunken md:h-dvh md:flex-row md:overflow-hidden";

// panel is the page's one raised surface. On a desk it is inset from the top
// strip, the right and the bottom, and from the left once the sidebar hides;
// on a phone it runs edge to edge.
const panel = "min-w-0 flex-1 bg-background-surface md:min-h-0 md:overflow-y-auto md:rounded-container md:border md:border-border-subtle md:shadow-(--shadow-low)";

// AppShell is the signed-in frame: the sidebar and the top strip on a desk, the
// top and bottom bars on a phone, and the page between them. [ hides and
// shows the sidebar.
export function AppShell({ active, role, crumbs, inboxCount = 0, settingsAttention = false, handle, avatar, onOpenPalette, signOut, children }: Omit<ShellProps, "inboxCount" | "settingsAttention"> & Partial<Pick<ShellProps, "inboxCount" | "settingsAttention">> & { crumbs: Crumb[]; children?: ReactNode }) {
  const [sidebarOpen, setSidebarOpen] = useState(true);
  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (!isSidebarShortcut(event, document)) return;
      event.preventDefault();
      setSidebarOpen(open => !open);
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, []);

  return <div className={frame}>
    {sidebarOpen && <Sidebar active={active} role={role} inboxCount={inboxCount} settingsAttention={settingsAttention} handle={handle} avatar={avatar} onOpenPalette={onOpenPalette} signOut={signOut} />}
    <PhoneTopBar active={active} role={role} settingsAttention={settingsAttention} onOpenPalette={onOpenPalette} signOut={signOut} />
    <div className={cn("flex min-w-0 flex-1 flex-col md:min-h-0 md:pr-2 md:pb-2", !sidebarOpen && "md:pl-2")}>
      <TopStrip crumbs={crumbs} sidebarOpen={sidebarOpen} onToggleSidebar={() => setSidebarOpen(open => !open)} />
      <main id={pageId} className={cn("app-main", panel, phoneBarSpace)}>{children}</main>
    </div>
    <PhoneBar active={active} role={role} inboxCount={inboxCount} />
  </div>;
}

const bootLabelWidths = ["w-12", "w-20", "w-16", "w-10"];

// BootSkeleton holds the shell's place while Jidoka checks who is signed in:
// the same frame, with the page as a title and rows.
export function BootSkeleton() {
  return <div className={frame}>
    <aside aria-hidden="true" className="hidden w-64 shrink-0 flex-col gap-4 px-3 pt-2 pb-3 md:flex">
      <div className="flex h-(--size-element-md) items-center px-2"><Brand /></div>
      <div className="flex gap-2">
        <Skeleton shape="control" className="flex-1" />
        <Skeleton shape="control" className="w-16" />
      </div>
      {groups.map(group => <div key={group} className="flex flex-col">
        {groupHeadings[group] && <div className="px-2 pt-4 pb-2"><Skeleton className="h-4 w-14" /></div>}
        <div className="flex flex-col gap-1">
          {navigation.filter(item => item.group === group).map(({ page }, index) => <div key={page} className="flex h-(--size-element-md) items-center gap-2 px-2">
            <Skeleton className="size-(--size-icon-md) shrink-0" />
            <Skeleton className={bootLabelWidths[index % bootLabelWidths.length]} />
          </div>)}
        </div>
      </div>)}
    </aside>
    <header aria-hidden="true" className="flex h-(--size-row-touch) max-md:sticky max-md:top-0 items-center border-b border-border-subtle bg-background-sunken px-2 md:hidden">
      <Brand className="px-2" />
    </header>
    <div className="flex min-w-0 flex-1 flex-col md:min-h-0 md:pr-2 md:pb-2">
      <div aria-hidden="true" className="hidden h-12 shrink-0 items-center gap-2 md:flex">
        <Skeleton className="size-(--size-element-sm) shrink-0" />
        <Skeleton className="w-24" />
      </div>
      <main className={cn("app-main", panel, phoneBarSpace)}>
        <div role="status" aria-busy="true" className="flex flex-col gap-6 px-4 pt-6 md:px-8">
          <span className="sr-only">Loading Jidoka</span>
          <Skeleton shape="title" />
          <div className="flex flex-col gap-2">
            {[0, 1, 2, 3, 4].map(row => <Skeleton key={row} shape="row" />)}
          </div>
        </div>
      </main>
    </div>
    <div aria-hidden="true" className="fixed inset-x-0 bottom-0 grid h-(--size-row-touch) grid-cols-5 items-center justify-items-center border-t border-border-subtle bg-background-sunken md:hidden">
      {phoneBarPages.map(page => <Skeleton key={page} className="size-(--size-icon-md)" />)}
    </div>
  </div>;
}
