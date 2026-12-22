const descriptions = {
  checkout: "Clones your repository",
  implement: "An agent makes the change and tests it",
  check: "Runs your checks",
  publish: "Opens one pull request",
  "merge-gate": "An agent rates the risk",
  merge: "Code applies the merge rule",
};

/** Reads the names of the steps from the YAML of a pipeline, in their order. */
export function stepNames(pipeline) {
  const steps = pipeline.split(/^steps:.*$/m)[1]?.split(/^\S/m)[0] ?? "";
  const items = steps.match(/^ {2}- .*$/gm) ?? [];
  if (items.length === 0) throw new Error("the pipeline has no steps, a list of lines such as `  - name: checkout`");
  return items.map((item) => {
    const name = item.match(/^ {2}- name: ([\w-]+)$/)?.[1];
    if (!name) throw new Error(`the pipeline has a step that does not start with its name: ${item.trim()}`);
    return name;
  });
}

export function describeSteps(names) {
  const unknown = names.filter((name) => !Object.hasOwn(descriptions, name));
  if (unknown.length > 0) throw new Error(`the landing page has no text for the step ${unknown.join(", ")}: add it to src/line/steps.js`);
  const gone = Object.keys(descriptions).filter((name) => !names.includes(name));
  if (gone.length > 0) throw new Error(`the default pipeline has no step ${gone.join(", ")}: remove its text from src/line/steps.js`);
  return names.map((name) => ({ name, description: descriptions[name] }));
}
