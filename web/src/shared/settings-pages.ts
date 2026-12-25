import { UserRole } from "@/gen/jidoka/v1/identity_pb";

export type SettingsPage = { page: string; label: string; admin: boolean };

// In the side nav's order. A role opens Settings on the first page it may see.
export const settingsPages: SettingsPage[] = [
  { page: "projects", label: "Projects", admin: true },
  { page: "integrations", label: "Integrations", admin: true },
  { page: "team", label: "Team", admin: true },
  { page: "tokens", label: "Tokens", admin: true },
  { page: "account", label: "My account", admin: false },
];

const integrationPages: SettingsPage[] = [
  { page: "integrations/github", label: "GitHub", admin: true },
  { page: "integrations/linear", label: "Linear", admin: true },
];

const mayOpen = (role: UserRole) => (entry: SettingsPage) => role === UserRole.ADMIN || !entry.admin;

export function visibleSettingsPages(role: UserRole = UserRole.ADMIN): SettingsPage[] {
  return settingsPages.filter(mayOpen(role));
}

export function openSettingsPages(role: UserRole = UserRole.ADMIN): SettingsPage[] {
  return [...settingsPages, ...integrationPages].filter(mayOpen(role));
}

export function defaultSettingsPage(role: UserRole = UserRole.ADMIN): string {
  return visibleSettingsPages(role)[0].page;
}

export function settingsTopic(page: string): string {
  return page.split("/")[0];
}

export function resolveSettingsPage(page: string, role: UserRole = UserRole.ADMIN): string {
  return openSettingsPages(role).some(entry => entry.page === page) ? page : defaultSettingsPage(role);
}
