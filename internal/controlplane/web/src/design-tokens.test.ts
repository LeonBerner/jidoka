import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";
import { appStyles, scanned } from "./test-files";

// The design system's tokens live in docs/design-system/tokens.css. These
// tests hold every colour pair the system promises to WCAG AA, in both themes.
// Hairlines, the hover ground and the status tints are translucent. So the tests
// lay each over what it sits on, the way a browser blends it, before they measure it.

const docs = readFileSync(join(import.meta.dirname, "../../../../docs/design-system/tokens.css"), "utf8").replace(/\/\*[\s\S]*?\*\//g, "");
const states = ["stopped", "attention", "running", "queued", "done", "cancelled"];
const surfaces = ["sunken", "body", "surface", "overlay"];

type Theme = Record<string, string>;

function themes() {
  const block = (selector: string) => {
    const start = docs.indexOf(`${selector} {`);
    expect(start, `${selector} block`).not.toBe(-1);
    return Object.fromEntries([...docs.slice(start, docs.indexOf("}", start)).matchAll(/(--[\w-]+):\s*([^;]+);/g)].map((m) => [m[1], m[2].trim()]));
  };
  return { light: block(`:root, [data-theme="light"]`), dark: block(`[data-theme="dark"]`) };
}

// oklch reads oklch(L C H) or oklch(L C H / A) as linear sRGB and its alpha.
function oklch(value: string) {
  const m = /^oklch\(([\d.]+) ([\d.]+) ([\d.]+)(?: \/ ([\d.]+))?\)$/.exec(value);
  expect(m, `oklch(), got ${value}`).toBeTruthy();
  if (!m) throw new Error(`oklch(), got ${value}`);
  const [L, C, H] = m.slice(1, 4).map(Number);
  const h = (H * Math.PI) / 180, a = C * Math.cos(h), b = C * Math.sin(h);
  const l = (L + 0.3963377774 * a + 0.2158037573 * b) ** 3;
  const mm = (L - 0.1055613458 * a - 0.0638541728 * b) ** 3;
  const s = (L - 0.0894841775 * a - 1.291485548 * b) ** 3;
  const linear = [
    4.0767416621 * l - 3.3077115913 * mm + 0.2309699292 * s,
    -1.2684380046 * l + 2.6097574011 * mm - 0.3413193965 * s,
    -0.0041960863 * l - 0.7034186147 * mm + 1.707614701 * s,
  ];
  return { linear, alpha: m[4] === undefined ? 1 : Number(m[4]) };
}

const encode = (c: number) => (c <= 0.0031308 ? 12.92 * c : 1.055 * c ** (1 / 2.4) - 0.055);
const decode = (c: number) => (c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4);

// over lays a colour on an opaque ground, both gamma-encoded sRGB, and gives
// the opaque colour a person sees.
function over(value: string, ground: number[]) {
  const { linear, alpha } = oklch(value);
  return linear.map((c, i) => encode(Math.min(1, Math.max(0, c))) * alpha + ground[i] * (1 - alpha));
}

const white = [1, 1, 1];

// grounds are what text and marks sit on: each surface, which must be opaque,
// and the hover ground laid over each.
function grounds(theme: Theme) {
  const flat = surfaces.map((surface) => {
    const token = `--color-background-${surface}`;
    expect(theme[token], `${token} is declared`).toBeTruthy();
    expect(oklch(theme[token]).alpha, `${token} is opaque`).toBe(1);
    return { name: token, rgb: over(theme[token], white) };
  });
  const hover = theme["--color-background-hover"];
  expect(hover, "--color-background-hover is declared").toBeTruthy();
  return [...flat, ...flat.map(({ name, rgb }) => ({ name: `--color-background-hover over ${name}`, rgb: over(hover, rgb) }))];
}

function luminance(rgb: number[]) {
  const [r, g, b] = rgb.map(decode);
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}

function contrast(x: number[], y: number[]) {
  const [a, b] = [luminance(x), luminance(y)].sort((p, q) => q - p);
  return (a + 0.05) / (b + 0.05);
}

// atLeast checks fg, laid over ground, against the ground. It is soft, so one
// run lists every pair that falls short.
function atLeast(name: string, theme: Theme, fg: string, ground: { name: string; rgb: number[] }, ratio: number) {
  expect(theme[fg], `${name}: ${fg} is declared`).toBeTruthy();
  const got = contrast(over(theme[fg], ground.rgb), ground.rgb);
  expect.soft(got >= ratio, `${name}: ${fg} on ${ground.name} is ${got.toFixed(2)}:1, needs ${ratio}:1`).toBeTruthy();
}

test("every job state has a solid, a tint and a foreground in both themes, inside sRGB", () => {
  for (const [name, theme] of Object.entries(themes())) {
    for (const state of states) {
      for (const suffix of ["", "-tint", "-fg"]) {
        const token = `--status-${state}${suffix}`;
        expect(theme[token], `${name}: ${token}`).toBeTruthy();
        expect(oklch(theme[token]).linear.every((c) => c >= -0.002 && c <= 1.002), `${name}: ${token} is out of sRGB gamut`).toBeTruthy();
      }
    }
  }
});

test("status text passes AA on its tint over every ground and on every ground; the solid passes 3:1 as a graphic", () => {
  for (const [name, theme] of Object.entries(themes())) {
    for (const ground of grounds(theme)) {
      for (const state of states) {
        const tint = `--status-${state}-tint`;
        expect(theme[tint], `${name}: ${tint} is declared`).toBeTruthy();
        atLeast(name, theme, `--status-${state}-fg`, { name: `${tint} over ${ground.name}`, rgb: over(theme[tint], ground.rgb) }, 4.5);
        atLeast(name, theme, `--status-${state}-fg`, ground, 4.5);
        atLeast(name, theme, `--status-${state}`, ground, 3);
      }
    }
  }
});

test("every ink passes AA on every ground, and controls and focus stand out", () => {
  for (const [name, theme] of Object.entries(themes())) {
    for (const ground of grounds(theme)) {
      for (const text of ["primary", "secondary", "tertiary"]) atLeast(name, theme, `--color-text-${text}`, ground, 4.5);
      atLeast(name, theme, "--focus-outline-color", ground, 3);
      atLeast(name, theme, "--color-border-control", ground, 3);
      atLeast(name, theme, "--color-accent", ground, 3);
    }
    for (const button of ["--color-accent", "--color-accent-hover"]) {
      expect(theme[button], `${name}: ${button} is declared`).toBeTruthy();
      atLeast(name, theme, "--color-on-accent", { name: button, rgb: over(theme[button], white) }, 4.5);
    }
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

test("the app's tokens are the design system's, in both themes", () => {
  const scales = docs.slice(docs.indexOf("}", docs.indexOf(`[data-theme="dark"] {`)));
  // --animate-spin-running is Tailwind's animation utility, built from --duration-spin.
  const { "--animate-spin-running": spin, ...appLight } = declarations(appStyles, "@theme static {");
  expect(spin.includes("var(--duration-spin)"), "the running icon turns at --duration-spin").toBeTruthy();
  expect(appLight).toStrictEqual({ ...declarations(docs, `:root, [data-theme="light"] {`), ...declarations(scales, ":root {") });
  expect(declarations(appStyles, "@media (prefers-color-scheme: dark) {")).toStrictEqual(declarations(docs, `[data-theme="dark"] {`));
});

// The token layer is styles.css, and every class is a Tailwind utility on its
// tokens. A screen or primitive that writes its own colour or length has
// stepped outside it. The few that must are named beside the rule, and each
// must still need it.
test("every screen and primitive draws from the tokens: no class of its own, colour literal, length or inline style", () => {
  expect(appStyles.replace(/\/\*[\s\S]*?\*\//g, ""), "styles.css styles no class: the old screens' blocks are gone").not.toMatch(/(?:^|[\s,{}])\.[a-z]/);
  const sources = scanned(import.meta.glob<string>(["./**/*.{ts,tsx}", "!./gen/**", "!./**/*.test.ts", "!./test-*.ts"], { query: "?raw", import: "default", eager: true }),
    "./components/ui/", "./job/", "./jobs/", "./runners/", "./factory/", "./settings/", "./sign-in.tsx", "./gallery.tsx");
  const banned: [RegExp, string, allowed: string[]][] = [
    [/#[0-9a-f]{3,8}\b/i, "a hex colour", []],
    [/\b(?:rgba?|hsla?|oklch|oklab|lab|lch|color-mix)\(/, "a colour function", []],
    // A hairline in a calc, the Home side column and code a size under its text have no token.
    [/\d(?:px|rem|em)\b/, "a px, rem or em length", ["./app-shell.tsx", "./new-job/new-job-form.tsx", "./home/home-page.tsx", "./components/ui/code.tsx"]],
    // The current page's 2px bar, and status icons set down to the first line of text beside them.
    [/[\w:]-\d+\.5\b/, "a half step off the 4px grid", ["./app-shell.tsx", "./home/needs-you.tsx", "./home/on-the-line.tsx"]],
    // A meter's and a chart's bars are as long as the numbers they show.
    [/\bstyle=\{/, "an inline style", ["./components/ui/meter.tsx", "./insights/runs-chart.tsx"]],
  ];
  for (const [path, source] of sources) {
    const code = source.replace(/\/\/.*$/gm, "").replace(/\/\*[\s\S]*?\*\//g, "");
    for (const [pattern, what, allowed] of banned) {
      if (allowed.includes(path)) expect(code, `${path} no longer has ${what}: take it off the list`).toMatch(pattern);
      else expect(code, `${path} has ${what}`).not.toMatch(pattern);
    }
  }
});
