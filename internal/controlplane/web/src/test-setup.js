import { Blob } from "node:buffer";
import { TextEncoder } from "node:util";
import { URL, URLSearchParams } from "node:url";
import { beforeEach, vi } from "vitest";

// The jsdom environment swaps in its own URL, Blob and Uint8Array. Node's
// callers refuse them: node:fs takes no jsdom URL as a path, and the protobuf
// runtime takes no jsdom Uint8Array for bytes that TextEncoder made. Tests keep
// Node's, as they did before there was an environment.
Object.assign(globalThis, { URL, URLSearchParams, Blob, Uint8Array: new TextEncoder().encode("").constructor });

// Each test loads the app's modules anew: main.tsx mounts into that test's
// document, and no module state carries over from the test before.
beforeEach(() => vi.resetModules());
