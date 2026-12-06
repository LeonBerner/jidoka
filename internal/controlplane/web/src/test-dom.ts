// Typed ways to find elements in the document a test mounted into. A selector
// that matches nothing throws, naming the selector, where querySelector would
// return null for the next line to trip over.

// query is the first element under scope that matches selector. Name the
// element type when the test reads what only it has, such as value or click:
// query<HTMLInputElement>("#name").value.
export function query<T extends Element = HTMLElement>(selector: string, scope: ParentNode = document): T {
  const found = scope.querySelector<T>(selector);
  if (!found) throw new Error(`nothing matches ${selector}`);
  return found;
}

// queryAll is every element under scope that matches selector, as an array.
export function queryAll<T extends Element = HTMLElement>(selector: string, scope: ParentNode = document): T[] {
  return [...scope.querySelectorAll<T>(selector)];
}
