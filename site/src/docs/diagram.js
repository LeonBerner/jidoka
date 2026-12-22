import { renderMermaidSVG } from "beautiful-mermaid";

/**
 * Draws a Mermaid diagram as an SVG. The style of the library loads a font from another host, and
 * the policy of the site blocks inline styles, so docs.css has the colours and the font instead.
 */
export function drawDiagram(source) {
  return renderMermaidSVG(source, { padding: 2, layerSpacing: 20 })
    .replace(/<style>[\s\S]*?<\/style>/, "")
    .replace(/^(<svg [^>]*?) style="[^"]*"/, "$1");
}
