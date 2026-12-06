import { readFile } from "node:fs/promises";
import { expect, test } from "vitest";
import { srcDir } from "./test-files";

// The design system's tokens live in docs/design-system/tokens.css. These
// tests hold every colour pair the system promises to WCAG AA, in both themes.

const tokensURL = new URL("../../../../docs/design-system/tokens.css", srcDir);
const states = ["stopped", "attention", "running", "queued", "done", "cancelled"];
const surfaces = ["sunken", "body", "surface", "overlay", "hover"];

async function themes() {
  const css = (await readFile(tokensURL, "utf8")).replace(/\/\*[\s\S]*?\*\//g, "");
  const block = (selector: string) => {
    const start = css.indexOf(`${selector} {`);
    expect(start, `${selector} block`).not.toBe(-1);
    return Object.fromEntries([...css.slice(start, css.indexOf("}", start)).matchAll(/(--[\w-]+):\s*([^;]+);/g)].map((m) => [m[1], m[2].trim()]));
  };
  return { dark: block(`:root, [data-theme="dark"]`), light: block(`[data-theme="light"]`) };
}

function oklch(value: string) {
  const m = /^oklch\(([\d.]+) ([\d.]+) ([\d.]+)\)$/.exec(value);
  expect(m, `opaque oklch(), got ${value}`).toBeTruthy();
  if (!m) throw new Error(`opaque oklch(), got ${value}`);
  const [L, C, H] = m.slice(1).map(Number);
  const h = (H * Math.PI) / 180, a = C * Math.cos(h), b = C * Math.sin(h);
  const l = (L + 0.3963377774 * a + 0.2158037573 * b) ** 3;
  const mm = (L - 0.1055613458 * a - 0.0638541728 * b) ** 3;
  const s = (L - 0.0894841775 * a - 1.291485548 * b) ** 3;
  return [
    4.0767416621 * l - 3.3077115913 * mm + 0.2309699292 * s,
    -1.2684380046 * l + 2.6097574011 * mm - 0.3413193965 * s,
    -0.0041960863 * l - 0.7034186147 * mm + 1.707614701 * s,
  ];
}

function luminance(value: string) {
  const [r, g, b] = oklch(value).map((c) => Math.min(1, Math.max(0, c)));
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}

function contrast(x: string, y: string) {
  const [a, b] = [luminance(x), luminance(y)].sort((p, q) => q - p);
  return (a + 0.05) / (b + 0.05);
}

function atLeast(theme: Record<string, string>, name: string, fg: string, bg: string, ratio: number) {
  expect(theme[fg], `${name}: ${fg} is declared`).toBeTruthy();
  expect(theme[bg], `${name}: ${bg} is declared`).toBeTruthy();
  const got = contrast(theme[fg], theme[bg]);
  expect(got >= ratio, `${name}: ${fg} on ${bg} is ${got.toFixed(2)}:1, needs ${ratio}:1`).toBeTruthy();
}

test("every job state has a solid, a tint and a foreground in both themes, inside sRGB", async () => {
  for (const [name, theme] of Object.entries(await themes())) {
    for (const state of states) {
      for (const suffix of ["", "-tint", "-fg"]) {
        const token = `--status-${state}${suffix}`;
        expect(theme[token], `${name}: ${token}`).toBeTruthy();
        expect(oklch(theme[token]).every((c) => c >= -0.002 && c <= 1.002), `${name}: ${token} is out of sRGB gamut`).toBeTruthy();
      }
    }
  }
});

test("status text passes AA on its tint and on every surface; the solid passes 3:1 as a graphic", async () => {
  for (const [name, theme] of Object.entries(await themes())) {
    for (const state of states) {
      atLeast(theme, name, `--status-${state}-fg`, `--status-${state}-tint`, 4.5);
      for (const surface of surfaces) {
        atLeast(theme, name, `--status-${state}-fg`, `--color-background-${surface}`, 4.5);
        atLeast(theme, name, `--status-${state}`, `--color-background-${surface}`, 3);
      }
    }
  }
});

test("every ink passes AA on every surface, and controls and focus stand out", async () => {
  for (const [name, theme] of Object.entries(await themes())) {
    for (const surface of surfaces) {
      for (const text of ["primary", "secondary", "tertiary"]) atLeast(theme, name, `--color-text-${text}`, `--color-background-${surface}`, 4.5);
      atLeast(theme, name, "--focus-outline-color", `--color-background-${surface}`, 3);
      atLeast(theme, name, "--color-border-control", `--color-background-${surface}`, 3);
      atLeast(theme, name, "--color-accent", `--color-background-${surface}`, 3);
    }
    atLeast(theme, name, "--color-on-accent", "--color-accent", 4.5);
    atLeast(theme, name, "--color-on-accent", "--color-accent-hover", 4.5);
  }
});

// declarations reads the custom properties in css from the first line that
// starts with opener to the closing brace at its indent.
function declarations(css: string, opener: string) {
  const start = css.indexOf(opener);
  expect(start, opener).not.toBe(-1);
  const indent = opener.match(/^ */)?.[0] ?? "";
  const end = css.indexOf(`\n${indent}}`, start);
  const body = css.slice(start, end).replace(/\/\*[\s\S]*?\*\//g, "");
  return Object.fromEntries([...body.matchAll(/(--[\w-]+):\s*([^;]+);/g)].map((m) => [m[1], m[2].trim().replace(/\s+/g, " ")]));
}

test("the app's tokens are the design system's, in both themes", async () => {
  const docs = (await readFile(tokensURL, "utf8")).replace(/\/\*[\s\S]*?\*\//g, "");
  const scales = docs.slice(docs.indexOf(`[data-theme="light"] {`));
  const app = await readFile(new URL("./styles.css", srcDir), "utf8");
  // --animate-spin-running is Tailwind's animation utility, built from --duration-spin.
  const { "--animate-spin-running": spin, ...appDark } = declarations(app, "@theme static {");
  expect(spin.includes("var(--duration-spin)"), "the running icon turns at --duration-spin").toBeTruthy();
  expect(appDark).toStrictEqual({ ...declarations(docs, `:root, [data-theme="dark"] {`), ...declarations(scales, ":root {") });
  expect(declarations(app, "@media (prefers-color-scheme: light) {")).toStrictEqual(declarations(docs, `[data-theme="light"] {`));
});
