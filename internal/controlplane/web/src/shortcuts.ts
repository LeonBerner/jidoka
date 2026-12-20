type KeyEvent = Pick<KeyboardEvent, "defaultPrevented" | "isComposing" | "repeat" | "ctrlKey" | "metaKey" | "altKey" | "shiftKey" | "key">;

// The platform fields browsers expose beyond lib.dom: userAgentData is
// Chromium's.
type PlatformSource = { userAgentData?: { platform?: string }; platform?: string };

// Single-key shortcuts must not hijack typing in these.
export function isEditableTarget(node: EventTarget | null | undefined): boolean {
  let current = node as Node | null | undefined;
  while (current && current.nodeType !== 1) current = current.parentElement || current.parentNode;
  if (!current) return false;
  const element = current as HTMLElement;
  if (element.closest?.("input, textarea, select")) return true;
  if (element.isContentEditable) return true;
  for (let el: HTMLElement | null = element; el && el.nodeType === 1; el = el.parentElement) {
    const attr = el.getAttribute?.("contenteditable");
    if (attr !== null && attr !== undefined) {
      const value = attr.toLowerCase();
      if (value === "" || value === "true" || value === "plaintext-only") return true;
      if (value === "false") return false;
    }
  }
  return false;
}

export function hasOpenDialog(doc: Document | null = typeof document !== "undefined" ? document : null): boolean {
  if (!doc?.querySelector) return false;
  return Boolean(doc.querySelector(
    '[role="dialog"]:not([hidden]):not([aria-hidden="true"]), [role="alertdialog"]:not([hidden]):not([aria-hidden="true"]), [aria-modal="true"]:not([hidden]):not([aria-hidden="true"]), dialog[open]',
  ));
}

export function isBareKey(key: string, event: KeyEvent & { target: EventTarget | null }, doc: Document | null): boolean {
  if (!event || event.defaultPrevented || event.isComposing || event.repeat) return false;
  if (event.ctrlKey || event.metaKey || event.altKey || event.shiftKey) return false;
  if (event.key !== key) return false;
  if (isEditableTarget(event.target) || isEditableTarget(doc?.activeElement)) return false;
  if (hasOpenDialog(doc)) return false;
  return true;
}

export function isNewJobShortcut(event: KeyEvent & { target: EventTarget | null }, doc: Document | null = typeof document !== "undefined" ? document : null): boolean {
  return isBareKey("n", event, doc);
}

export function isSidebarShortcut(event: KeyEvent & { target: EventTarget | null }, doc: Document | null = typeof document !== "undefined" ? document : null): boolean {
  return isBareKey("[", event, doc);
}

// isPaletteShortcut reports whether a keydown event opens the command palette:
// ⌘K on a Mac, Ctrl+K elsewhere. Both work everywhere, even in a text field,
// because a modifier key cannot type text.
export function isPaletteShortcut(event: KeyEvent): boolean {
  if (!event || event.defaultPrevented || event.isComposing || event.repeat) return false;
  if (event.altKey || event.shiftKey || event.metaKey === event.ctrlKey) return false;
  return event.key === "k" || event.key === "K";
}

export function isApplePlatform(nav: PlatformSource | null = typeof navigator !== "undefined" ? navigator : null): boolean {
  return /Mac|iPhone|iPad/.test(nav?.userAgentData?.platform || nav?.platform || "");
}

export function shortcutKeys(command: string, apple = isApplePlatform()): string[] {
  if (command === "palette") return [apple ? "⌘" : "Ctrl", "K"];
  if (command === "new-job") return ["N"];
  if (command === "sidebar") return ["["];
  return [];
}
