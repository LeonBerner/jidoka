// A Playwright reporter for CI, where a changed screenshot warns and does not fail the gate.
import { appendFileSync } from "node:fs";

export const changedScreen = "changed screen";

export default class ChangedScreens {
  changed = [];

  onTestEnd(test, result) {
    this.changed.push(...result.annotations.filter(({ type }) => type === changedScreen).map(({ description }) => description));
  }

  onEnd() {
    if (!this.changed.length) return;
    console.log(`Changed screens:\n${this.changed.sort().map(name => `  ${name}`).join("\n")}`);
    if (process.env.GITHUB_OUTPUT) appendFileSync(process.env.GITHUB_OUTPUT, `changed-screens=${this.changed.length}\n`);
  }
}
