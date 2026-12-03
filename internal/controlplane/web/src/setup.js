// The setup checklist's words, kept apart from the page so they can be tested.

// missingSteps lists the required checks that fail.
export function missingSteps(setup) {
  return (setup?.checks || []).filter(check => check.required && !check.ok);
}

// setupLine says how far setup has got, in one short sentence.
export function setupLine(setup) {
  const required = (setup?.checks || []).filter(check => check.required);
  const done = required.filter(check => check.ok).length;
  if (done === required.length) return "Jidoka is ready to take jobs.";
  return `${done} of ${required.length} required steps are done.`;
}

const segment = "[A-Za-z0-9][A-Za-z0-9_.-]{0,99}";
const ownerName = new RegExp(`^${segment}/${segment}$`);
const host = /^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+(:[0-9]{1,5})?$/;

// repoName turns what a person typed or pasted into the name Jidoka stores:
// owner/name on GitHub, host/owner/name on another forge. It returns "" when
// the text is not a repository.
export function repoName(text) {
  const value = text.trim().replace(/^https?:\/\//i, "").replace(/\/+$/, "").replace(/\.git$/i, "");
  if (ownerName.test(value)) return value;
  const slash = value.indexOf("/");
  const [server, rest] = [value.slice(0, slash).toLowerCase(), value.slice(slash + 1)];
  if (slash < 0 || !host.test(server) || !ownerName.test(rest)) return "";
  return server === "github.com" ? rest : `${server}/${rest}`;
}

// shouldOpenSetup is true when someone opens the app at its start page and a
// required step is missing, so a new install starts on the Settings overview.
export function shouldOpenSetup(setup, hash) {
  return missingSteps(setup).length > 0 && ["", "#", "#/", "#/dashboard"].includes(hash);
}

// factoryUpdates lists shipped factory files that are out of date or missing.
export function factoryUpdates(setup) {
  return setup?.factory_updates || [];
}

// settingsNeedAttention is true when a required setup step is missing or
// shipped factory files are out of date.
export function settingsNeedAttention(setup) {
  return missingSteps(setup).length > 0 || factoryUpdates(setup).length > 0;
}
