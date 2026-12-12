"""Tests which pull requests CI treats as docs only."""

import unittest

from ci_changes import changes_code


class ChangesCodeTest(unittest.TestCase):
    def test_docs_only(self):
        for paths in (
            ["README.md"],
            ["VISION.md", "docs/configuration.md"],
            ["docs/screenshots/home.png"],
            ["internal/engine/AGENTS.md", "GLOSSARY.md"],
        ):
            with self.subTest(paths=paths):
                self.assertFalse(changes_code(paths))

    def test_code(self):
        for paths in (
            [],
            ["internal/engine/engine.go"],
            ["docs/configuration.md", "internal/config/config.go"],
            ["docs/design-system/tokens.css"],
            ["examples/factory/agents/implement.md"],
            [".jidoka/verify/merge/SKILL.md"],
            [".github/workflows/ci.yml"],
            ["scripts/docs-tests.txt"],
            ["LICENSE"],
        ):
            with self.subTest(paths=paths):
                self.assertTrue(changes_code(paths))


if __name__ == "__main__":
    unittest.main()
