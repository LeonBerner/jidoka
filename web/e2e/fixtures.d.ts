import type { JsonValue } from "@bufbuild/protobuf";

export interface FixtureResponse {
  status?: number;
  body?: JsonValue;
  from?: string;
}

export interface Scenario {
  name: string;
  description: string;
  responses: Record<string, FixtureResponse>;
}

export const now: string;
export const scenarioNames: string[];
export function loadScenario(name: string, seen?: string[]): Scenario;
export function parseKey(key: string): { method: string; pathname: string; params: [string, string][]; message: Record<string, JsonValue> };
export function respond(scenario: Scenario, method: string, href: string, body?: string): { status: number; body: JsonValue };
export function isStream(pathname: string): boolean;
