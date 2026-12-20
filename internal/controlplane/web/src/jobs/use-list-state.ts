import { useEffect, useState } from "react";
import { parseKept, parseSavedViews } from "./list";

// The list as a person left it lasts for the visit. So a person who opens a job
// and comes back finds it as it was, and a new tab starts with every job. Saved
// views last in this browser.
const keptKey = "jidoka-jobs";
const savedKey = "jidoka-jobs-views";

// A browser may refuse storage, as a private window can, so each read and
// write may fail. The list then keeps what it has for as long as it is open.
function read(storage: () => Storage, key: string): string | null {
  try {
    return storage().getItem(key);
  } catch {
    return null;
  }
}

function write(storage: () => Storage, key: string, value: string) {
  try {
    storage().setItem(key, value);
  } catch {
    // Kept for as long as the page is open.
  }
}

export function useKeptList() {
  const [kept, setKept] = useState(() => parseKept(read(() => sessionStorage, keptKey)));
  useEffect(() => write(() => sessionStorage, keptKey, JSON.stringify(kept)), [kept]);
  return [kept, setKept] as const;
}

export function useSavedViews() {
  const [saved, setSaved] = useState(() => parseSavedViews(read(() => localStorage, savedKey)));
  useEffect(() => write(() => localStorage, savedKey, JSON.stringify(saved)), [saved]);
  return [saved, setSaved] as const;
}
