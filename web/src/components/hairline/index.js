import HL from "./kernel.js";
import andonFigure from "./andon.js";
import balanceFigure from "./balance.js";
import lineFigure from "./line.js";
import rackFigure from "./rack.js";

const { inject, mk } = HL;
const dressed = ["data-hairline", "role", "aria-label"];

const parameter = ([lo, mid, hi], intensity) =>
  intensity <= 0.5 ? lo + (intensity / 0.5) * (mid - lo) : mid + ((intensity - 0.5) / 0.5) * (hi - mid);

function figure({ name, range, mount }) {
  return (el, { label, intensity, onRead }) => {
    inject(document);
    el.setAttribute("data-hairline", name);
    el.setAttribute("role", "img");
    el.setAttribute("aria-label", label);
    const svg = mk("svg", { viewBox: "0 0 400 320", "aria-hidden": "true" }, el);
    const read = { set textContent(text) { onRead(text); } };
    read.textContent = "rest";
    const engine = mount({ stage: el, svg, read }, parameter(range, intensity));
    return {
      destroy() {
        engine.destroy();
        svg.remove();
        for (const attribute of dressed) el.removeAttribute(attribute);
      },
    };
  };
}

export const andon = figure(andonFigure);
export const balance = figure(balanceFigure);
export const line = figure(lineFigure);
export const rack = figure(rackFigure);
