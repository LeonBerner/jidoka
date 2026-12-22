const TOKENS = "/docs/design-system/tokens.css";
const DARK = /\[data-theme="dark"\]\s*\{([^{}]*)\}/g;

/**
 * Makes the dark tokens follow the system. tokens.css puts them under [data-theme="dark"], which
 * only a script could set, and a page of the site has no script for it.
 */
export function followSystemTheme(css) {
  const blocks = css.match(DARK)?.length ?? 0;
  if (blocks !== 1) throw new Error(`${TOKENS} has ${blocks} blocks for [data-theme="dark"], not 1`);
  return css.replace(DARK, (_, tokens) => `@media (prefers-color-scheme: dark) {\n:root {${tokens}}\n}`);
}

export default function systemTheme() {
  return {
    name: "system-theme",
    enforce: "pre",
    transform(css, id) {
      if (id.split("?")[0].endsWith(TOKENS)) return { code: followSystemTheme(css), map: null };
    },
  };
}
