import { dirname, join } from "node:path/posix";
import { expect, test } from "vitest";
import { scanned } from "./files";

const sources = import.meta.glob<string>(["../**/*.ts", "../**/*.tsx"], { query: "?raw", import: "default", eager: true });

const mayImport: Record<string, string[]> = {
  "gen": ["gen"],
  "shared": ["shared", "gen"],
  "routes": ["shared", "gen"],
  "api": ["api", "shared", "gen"],
  "components/ui": ["components/ui", "components/hairline", "components/class-names", "components/clipboard"],
  "components": ["components", "api", "shared", "gen", "routes"],
  "shell": ["shell", "components", "api", "shared", "gen", "routes"],
  "features": ["components", "api", "shared", "gen", "routes"],
  "main": ["main", "features", "shell", "components", "api", "shared", "gen", "routes", "styles.css"],
};

const layerOf = (file: string) => file.split("/")[0].replace(/\.tsx?$/, "");
const importerOf = (file: string) => file.startsWith("components/ui/") ? "components/ui" : layerOf(file);
const featureOf = (file: string) => layerOf(file) === "features" ? file.split("/")[1] : undefined;
const isIn = (file: string, place: string) => file === place || file.startsWith(`${place}/`);
const isTest = (file: string) => file.endsWith(".test.ts") || layerOf(file) === "testing";

function targets(file: string, code: string): string[] {
  const named = [...code.matchAll(/(?:\bfrom|\bimport|\bimport\s*\(|\bvi\.(?:mock|importActual)\s*\()\s*["'`]([^"'`]+)["'`]/g)].map(found => found[1]);
  return named
    .filter(name => name.startsWith("@/") || name.startsWith("."))
    .map(name => name.startsWith("@/") ? name.slice(2) : join(dirname(file), name));
}

function wrongImports(file: string, code: string): string[] {
  const own = featureOf(file);
  return targets(file, code).filter(target => {
    if (own && featureOf(target) === own) return false;
    if (own && featureOf(target)) return true;
    return !isTest(file) && !mayImport[importerOf(file)]?.some(place => isIn(target, place));
  }).map(target => `${file} must not import ${target}`);
}

function usersOf(module: string, files: [path: string, code: string][], seen: string[] = []): string[] {
  const importers = files.filter(([path, code]) => !isTest(path) && targets(path, code).includes(module)).map(([path]) => path.replace(/\.tsx?$/, ""));
  return [...new Set(importers.flatMap(importer => {
    if (layerOf(importer) !== "shared") return featureOf(importer) ? `features/${featureOf(importer)}` : layerOf(importer);
    return seen.includes(importer) ? [] : usersOf(importer, files, [...seen, importer]);
  }))];
}

function isShared(module: string, files: [path: string, code: string][]): boolean {
  const users = usersOf(module, files);
  return users.filter(user => user.startsWith("features/")).length > 1 || users.includes("components") || users.includes("shell");
}

test("a feature never imports another feature, and no layer imports one above it", () => {
  const files = scanned(sources, "../main.tsx", "../api/", "../components/", "../shared/", "../features/", "../shell/");
  expect(files.flatMap(([path, code]) => wrongImports(join("testing", path), code))).toStrictEqual([]);
});

test("the rule finds a wrong import in each form it can take", () => {
  const home = "features/home/home-page.tsx";
  const crossed = [`${home} must not import features/job/page`];
  expect(wrongImports(home, 'import { JobPage } from "@/features/job/page";')).toStrictEqual(crossed);
  expect(wrongImports(home, 'import {\n  JobPage,\n} from "../job/page";')).toStrictEqual(crossed);
  expect(wrongImports(home, 'export * from "../job/page";')).toStrictEqual(crossed);
  expect(wrongImports(home, 'const page = lazy(() => import("@/features/job/page"));')).toStrictEqual(crossed);
  expect(wrongImports(home, "const page = lazy(() => import(`@/features/job/page`));")).toStrictEqual(crossed);
  expect(wrongImports(home, "const page = lazy(() => import(`@/features/${name}/page`));")).toHaveLength(1);
  expect(wrongImports("features/home/home-page.test.ts", 'import { JobPage } from "@/features/job/page";')).toHaveLength(1);
  expect(wrongImports(home, 'import { NeedsYou } from "./needs-you";\nimport { Button } from "@/components/ui/button";\nimport React from "react";')).toStrictEqual([]);

  expect(wrongImports("components/kbd.tsx", 'import { AppShell } from "@/shell/app-shell";')).toHaveLength(1);
  expect(wrongImports("components/ui/badge.tsx", 'import type { Job } from "@/gen/jidoka/v1/jobs_pb";')).toHaveLength(1);
  expect(wrongImports("components/ui/dialog.tsx", 'import { MergeButton } from "@/components/job/merge-button";\nimport { Section } from "../section";')).toHaveLength(2);
  expect(wrongImports("components/ui/dialog.tsx", 'import { cn } from "@/components/class-names";\nimport { IconButton } from "./icon-button";')).toStrictEqual([]);
  expect(wrongImports("shared/jobs.ts", 'import { useJob } from "../api/use-job";')).toHaveLength(1);
  expect(wrongImports("shell/app-shell.tsx", 'import { JobPage } from "@/features/job/page";')).toHaveLength(1);
  expect(wrongImports("api/live.ts", 'import { job } from "@/testing/fixtures";')).toHaveLength(1);
  expect(wrongImports("api/live.test.ts", 'import { JobPage } from "@/features/job/page";'), "a test outside the features can draw a screen").toStrictEqual([]);
});

const loadedAtOnce = (code: string) => targets("main.tsx", code.replace(/\bimport\s*\(/g, "load(")).filter(target => featureOf(target));

test("main.tsx loads at once no page but sign-in, so each other page has a file of its own", () => {
  const [, main] = scanned(sources, "../main.tsx").find(([path]) => path === "../main.tsx")!;
  expect(loadedAtOnce(main)).toStrictEqual(["features/sign-in/sign-in"]);
  expect(loadedAtOnce('import { SettingsPage } from "@/features/settings/shell";\nimport "./features/job/page";')).toStrictEqual(["features/settings/shell", "features/job/page"]);
  expect(loadedAtOnce('const JobPage = lazyPage(() => import("@/features/job/page").then(module => module.JobPage));')).toStrictEqual([]);
});

test("each file of shared/ has at least two features, components/ or shell/ that use it", () => {
  const files = scanned(sources, "../shared/", "../features/", "../components/", "../shell/").map(([path, code]): [string, string] => [join("testing", path), code]);
  const modules = files.map(([path]) => path).filter(path => layerOf(path) === "shared" && !isTest(path)).map(path => path.replace(/\.tsx?$/, ""));
  expect(modules.filter(module => !isShared(module, files))).toStrictEqual([]);
});

test("a file of shared/ that one feature uses is found, also through another file of shared/", () => {
  const words: [string, string] = ["shared/words.ts", 'import { day } from "./day";'];
  const home: [string, string] = ["features/home/home.ts", 'import { words } from "@/shared/words";'];
  expect(isShared("shared/words", [words, home])).toBe(false);
  expect(isShared("shared/day", [words, home])).toBe(false);
  expect(isShared("shared/day", [words, home, ["features/job/page.test.ts", 'import { day } from "@/shared/day";']]), "a test is no user").toBe(false);
  expect(isShared("shared/day", [words, home, ["features/job/page.tsx", 'import { day } from "@/shared/day";']])).toBe(true);
  expect(isShared("shared/day", [words, home, ["main.tsx", 'import { day } from "@/shared/day";'], ["routes.ts", 'import { day } from "./shared/day";']]), "main and the routes are no feature").toBe(false);
  expect(isShared("shared/day", [words, ["components/kbd.tsx", 'import { words } from "@/shared/words";']])).toBe(true);
});
