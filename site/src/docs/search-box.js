import { search, snippet } from "./search.js";

export function startSearch(box) {
  const input = box.querySelector("input");
  const panel = box.querySelector(".results");
  const status = box.querySelector("[role=status]");
  const list = box.querySelector("ul");
  let index;

  const load = () => {
    index ??= fetch(box.dataset.search).then((response) => {
      if (!response.ok) throw new Error(`The search index has the status ${response.status}`);
      return response.json();
    });
    index.catch(() => {
      index = undefined;
    });
    return index;
  };

  const show = (message, results = []) => {
    status.textContent = message;
    list.replaceChildren(...results.map(resultItem));
    panel.hidden = false;
  };

  const close = () => {
    panel.hidden = true;
  };

  const update = async () => {
    const query = input.value;
    if (!query.trim()) return close();
    try {
      const pages = await load();
      if (input.value !== query) return;
      const results = search(pages, query);
      show(describe(results.length), results);
    } catch {
      show("The search did not load. Type again to retry.");
    }
  };

  input.addEventListener("focus", () => load().catch(() => {}));
  input.addEventListener("focus", update);
  input.addEventListener("input", update);

  box.addEventListener("keydown", (event) => {
    const stops = [input, ...list.querySelectorAll("a")];
    const place = stops.indexOf(document.activeElement);
    if (event.key === "Escape" && !panel.hidden) {
      event.preventDefault();
      input.focus();
      close();
    } else if (event.key === "Enter" && place === 0 && !panel.hidden) {
      stops[1]?.click();
    } else if (["ArrowDown", "ArrowUp"].includes(event.key) && !panel.hidden) {
      event.preventDefault();
      stops[place + (event.key === "ArrowDown" ? 1 : -1)]?.focus();
    }
  });
  // A result on this page does not load the page again, so the panel would stay open.
  list.addEventListener("click", close);
  box.addEventListener("focusout", ({ relatedTarget }) => {
    if (relatedTarget && !box.contains(relatedTarget)) close();
  });
  document.addEventListener("pointerdown", ({ target }) => {
    if (!box.contains(target)) close();
  });
  document.addEventListener("keydown", (event) => {
    if (event.key.toLowerCase() !== "k" || !(event.metaKey || event.ctrlKey)) return;
    event.preventDefault();
    input.focus();
    input.select();
  });
}

function describe(count) {
  if (count === 0) return "No guide matches. Try one word, such as gate or sandbox.";
  return count === 1 ? "1 guide" : `${count} guides`;
}

function resultItem({ address, label, part, heading, text, words }) {
  const link = element("a", [
    element("strong", [part ? `${label}: ${part.toLowerCase()}` : label]),
    ...(heading ? [element("span", [heading])] : []),
    ...(text ? [element("small", snippet(text, words).map((piece) => (piece.match ? element("mark", [piece.text]) : piece.text)))] : []),
  ]);
  link.href = address;
  return element("li", [link]);
}

function element(name, children) {
  const node = document.createElement(name);
  node.append(...children);
  return node;
}
