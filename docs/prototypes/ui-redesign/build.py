"""Builds index.html from src.html: the Hairline kernel and the four figures go in at <!--FIGURES-->.

Run from anywhere: python3 docs/prototypes/ui-redesign/build.py
"""
from pathlib import Path

HERE = Path(__file__).resolve().parent
FIGURES = ["andon", "line", "rack", "balance"]

src = (HERE / "src.html").read_text()
assert src.count("<!--FIGURES-->") == 1

parts = [
    "<!-- Hairline kernel, MIT License, Copyright (c) 2026 Lucas Marques. See HAIRLINE-LICENSE. -->",
    f"<script>{(HERE / 'hairline-kernel.js').read_text()}</script>",
]
for name in FIGURES:
    code = (HERE / "figures" / f"{name}.js").read_text()
    assert "</script" not in code, name
    parts.append(f"<script>(() => {{\n{code}\n}})();</script>")

(HERE / "index.html").write_text(src.replace("<!--FIGURES-->", "\n".join(parts)))
print("wrote", HERE / "index.html")
