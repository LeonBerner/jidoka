import { expect, test } from "vitest";
import { UserRole } from "@/testing/fixtures";
import { defaultSettingsPage, openSettingsPages, resolveSettingsPage, settingsPages, settingsTopic, visibleSettingsPages } from "./settings-pages";

test("Settings has five pages, and an admin opens it on Projects", () => {
  expect(settingsPages.map(({ label }) => label)).toStrictEqual(["Projects", "Integrations", "Team", "Tokens", "My account"]);
  expect(defaultSettingsPage(UserRole.ADMIN)).toBe("projects");
});

test("a person who is not an admin sees only My account, and opens Settings on it", () => {
  expect(visibleSettingsPages(UserRole.ADMIN)).toStrictEqual(settingsPages);
  for (const role of [UserRole.MEMBER, UserRole.VIEWER]) {
    expect(visibleSettingsPages(role).map(({ page }) => page)).toStrictEqual(["account"]);
    expect(openSettingsPages(role).map(({ page }) => page), "nor the pages under Integrations").toStrictEqual(["account"]);
    expect(defaultSettingsPage(role)).toBe("account");
  }
});

test("GitHub and Linear are pages under Integrations", () => {
  expect(openSettingsPages(UserRole.ADMIN).filter(({ page }) => settingsTopic(page) !== page).map(({ page, label }) => [page, label])).toStrictEqual([
    ["integrations/github", "GitHub"],
    ["integrations/linear", "Linear"],
  ]);
  expect(settingsTopic("integrations/github")).toBe("integrations");
  expect(settingsTopic("team")).toBe("team");
});

test("a Settings address resolves to a page the role may open", () => {
  expect(resolveSettingsPage("projects", UserRole.ADMIN)).toBe("projects");
  expect(resolveSettingsPage("integrations/github", UserRole.ADMIN)).toBe("integrations/github");
  expect(resolveSettingsPage("integrations/github", UserRole.MEMBER)).toBe("account");
  expect(resolveSettingsPage("projects", UserRole.VIEWER)).toBe("account");
  expect(resolveSettingsPage("nonsense", UserRole.ADMIN)).toBe("projects");
  expect(resolveSettingsPage("account", UserRole.MEMBER)).toBe("account");
  for (const gone of ["overview", "github", "linear", "pipelines"]) expect(resolveSettingsPage(gone, UserRole.ADMIN), `${gone} is no page of Settings`).toBe("projects");
});
