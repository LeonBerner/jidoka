export function installCommand(readme) {
  const command = readme.match(/^curl .*\/install\.sh \| sh$/m)?.[0];
  if (!command) throw new Error("README.md has no install command, a line such as `curl ... /install.sh | sh`");
  return command;
}
