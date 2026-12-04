// isEditableTarget reports whether a DOM node is (or sits inside) a form field
// or contentEditable region where single-key shortcuts must not hijack typing.
export function isEditableTarget(node) {
  let current = node;
  while (current && current.nodeType !== 1) current = current.parentElement || current.parentNode;
  if (!current) return false;
  if (current.closest?.("input, textarea, select")) return true;
  if (current.isContentEditable) return true;
  for (let el = current; el && el.nodeType === 1; el = el.parentElement) {
    const attr = el.getAttribute?.("contenteditable");
    if (attr !== null && attr !== undefined) {
      const value = attr.toLowerCase();
      if (value === "" || value === "true" || value === "plaintext-only") return true;
      if (value === "false") return false;
    }
  }
  return false;
}

// hasOpenDialog reports whether a modal or dialog is currently open in the document.
export function hasOpenDialog(doc = typeof document !== "undefined" ? document : null) {
  if (!doc?.querySelector) return false;
  return Boolean(doc.querySelector(
    '[role="dialog"]:not([hidden]):not([aria-hidden="true"]), [role="alertdialog"]:not([hidden]):not([aria-hidden="true"]), [aria-modal="true"]:not([hidden]):not([aria-hidden="true"]), dialog[open]',
  ));
}

// isNewJobShortcut reports whether a keydown event should trigger the global
// "n" shortcut to open #/new.
export function isNewJobShortcut(event, doc = typeof document !== "undefined" ? document : null) {
  if (!event || event.defaultPrevented || event.isComposing || event.repeat) return false;
  if (event.ctrlKey || event.metaKey || event.altKey || event.shiftKey) return false;
  if (event.key !== "n") return false;
  if (isEditableTarget(event.target) || isEditableTarget(doc?.activeElement)) return false;
  if (hasOpenDialog(doc)) return false;
  return true;
}

// isPaletteShortcut reports whether a keydown event opens the command palette:
// ⌘K on a Mac, Ctrl+K elsewhere. Both work everywhere, even in a text field,
// because a modifier key cannot be typing.
export function isPaletteShortcut(event) {
  if (!event || event.defaultPrevented || event.isComposing || event.repeat) return false;
  if (event.altKey || event.shiftKey || event.metaKey === event.ctrlKey) return false;
  return event.key === "k" || event.key === "K";
}

// isApplePlatform picks which modifier the app shows: ⌘ on a Mac, iPhone or
// iPad, Ctrl everywhere else.
export function isApplePlatform(nav = typeof navigator !== "undefined" ? navigator : null) {
  return /Mac|iPhone|iPad/.test(nav?.userAgentData?.platform || nav?.platform || "");
}

// shortcutKeys are the keys of the app's shortcut for a command, or none. The
// command palette shows them beside the command.
export function shortcutKeys(command, apple = isApplePlatform()) {
  if (command === "palette") return [apple ? "⌘" : "Ctrl", "K"];
  if (command === "new-job") return ["N"];
  return [];
}
