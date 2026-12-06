import { beforeEach, vi } from "vitest";
// TEMP: removed once every file imports statically or resets modules itself.
// NO_RESET=1 runs without it, to prove a file does not need it.
beforeEach(() => { if (!process.env.NO_RESET) vi.resetModules(); });
