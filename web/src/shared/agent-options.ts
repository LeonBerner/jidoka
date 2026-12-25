export const optionNames = ["harness", "model", "effort", "advisor"] as const;

export type OptionName = typeof optionNames[number];

export type AgentOptions = Record<OptionName, string>;

// A factory file spells fallbackModel as fallback_model.
export const fileKey = (name: string): string => name.replace(/[A-Z]/g, letter => `_${letter.toLowerCase()}`);

export function readOptions(from: Partial<AgentOptions> = {}): AgentOptions {
  return Object.fromEntries(optionNames.map(name => [name, (from[name] ?? "").trim()])) as AgentOptions;
}

export function optionsMessage(options: Partial<AgentOptions> = {}): Partial<AgentOptions> | undefined {
  const given = Object.entries(readOptions(options)).filter(([, value]) => value);
  return given.length ? Object.fromEntries(given) : undefined;
}

export const noOptions = readOptions();

export function changedOptions(from: AgentOptions, to: AgentOptions): OptionName[] {
  return optionNames.filter(name => from[name] !== to[name]);
}

// The other options belong to their harness, so another harness clears them, as it does on the control plane.
export function withHarness(options: AgentOptions, harness: string): AgentOptions {
  return harness === options.harness ? options : { ...noOptions, harness };
}
