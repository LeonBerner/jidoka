"""Tests that every place that pins a tool pins the version in .tool-versions.

go.mod, CI, the deploy images and the dev container each name a toolchain version. A
pull request that bumps one of them fails here until it bumps the others too.
"""

import pathlib
import re
import unittest

REPO_ROOT = pathlib.Path(__file__).resolve().parent.parent
TOOL_VERSIONS = ".tool-versions"


def read_tool_versions(root):
    versions = {}
    for line in (root / TOOL_VERSIONS).read_text(encoding="utf-8").splitlines():
        line = line.split("#", 1)[0].strip()
        if line:
            tool, version = line.split()
            versions[tool] = version
    return versions


def dockerfiles(root):
    """Every Dockerfile under deploy/ and every file in .devcontainer/, found by name, so a new one is checked too."""
    found = [p for p in (root / "deploy").rglob("*Dockerfile*") if not p.name.endswith(".dockerignore")]
    found += [p for p in (root / ".devcontainer").rglob("*") if p.is_file()]
    return found


def workflows(root):
    return list((root / ".github" / "workflows").glob("*.y*ml"))


def go_mod(root):
    return [root / "go.mod"]


def from_image(image):
    # A FROM with no tag captures None and fails as a pin to no version.
    return re.compile(rf"^FROM\s+(?:--platform=\S+\s+)?(?:docker\.io/)?(?:library/)?{image}(?::([^-@\s]+))?(?=[-@\s]|$)", re.M)


# Each rule is a tool in .tool-versions, a pattern whose group is the version a file pins,
# and the files to search.
RULES = [
    ("golang", re.compile(r"^go\s+(\S+)\s*$", re.M), go_mod),
    ("golang", from_image("golang"), dockerfiles),
    ("golang", re.compile(r"\bgo-version:\s*['\"]?([^'\"\s]+)"), workflows),
    ("nodejs", from_image("node"), dockerfiles),
    ("nodejs", re.compile(r"\bnode-version:\s*['\"]?([^'\"\s]+)"), workflows),
    ("github-cli", re.compile(r"^ARG\s+GH_VERSION=(\S+)", re.M), dockerfiles),
    ("just", re.compile(r"^ARG\s+JUST_VERSION=(\S+)", re.M), dockerfiles),
    ("git", re.compile(r"^ARG\s+GIT_VERSION=(\S+)", re.M), dockerfiles),
]


def find_pins(root):
    """Each pin as (tool, version, path relative to root, line)."""
    pins = []
    for tool, pattern, files in RULES:
        for path in sorted(files(root)):
            text = path.read_text(encoding="utf-8")
            for match in pattern.finditer(text):
                line = text.count("\n", 0, match.start()) + 1
                pins.append((tool, match.group(1), path.relative_to(root).as_posix(), line))
    return pins


class ToolchainPinTests(unittest.TestCase):
    def test_every_pin_matches_tool_versions(self):
        versions = read_tool_versions(REPO_ROOT)
        drift = [
            f"{path}:{line} pins {tool} {version}, {TOOL_VERSIONS} says {versions.get(tool)}"
            for tool, version, path, line in find_pins(REPO_ROOT)
            if version != versions.get(tool)
        ]
        if drift:
            self.fail(f"the toolchain pins have drifted apart. Bump them together with {TOOL_VERSIONS}:\n  " + "\n  ".join(drift))

    def test_the_dev_container_pins_every_tool(self):
        # Also proves the patterns still match the files they read.
        pinned = {tool for tool, _, path, _ in find_pins(REPO_ROOT) if path.startswith(".devcontainer/")}
        self.assertEqual(pinned, set(read_tool_versions(REPO_ROOT)))

    def test_go_mod_pins_go(self):
        self.assertIn(("golang", "go.mod"), {(tool, path) for tool, _, path, _ in find_pins(REPO_ROOT)})


if __name__ == "__main__":
    unittest.main()
