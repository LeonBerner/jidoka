"""Tests which checks CI runs for the files that a pull request changes."""

import unittest

from ci_changes import changes_code, changes_site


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

    def test_the_site_is_not_code(self):
        for paths in (
            ["site/src/pages/index.astro"],
            ["site/package.json", "site/package-lock.json"],
            ["site/checks/rules.js", "docs/development.md"],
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
            ["site/package.json", "internal/engine/engine.go"],
            ["website/index.html"],
            ["site/public/favicon.svg"],
        ):
            with self.subTest(paths=paths):
                self.assertTrue(changes_code(paths))


class ChangesSiteTest(unittest.TestCase):
    def test_site(self):
        for paths in (
            [],
            ["site/src/pages/index.astro"],
            ["site/AGENTS.md"],
            ["site/public/favicon.svg"],
            ["internal/engine/engine.go", "site/astro.config.js"],
            ["docs/design-system/tokens.css"],
            ["README.md"],
            ["examples/factory/pipelines/default.yaml"],
            [".github/assets/harness-claude-light.svg"],
            [".tool-versions"],
            [".github/workflows/ci.yml"],
            ["scripts/ci_changes.py"],
            ["docs/configuration.md"],
            ["docs/README.md"],
            ["docs/local-factory/continuous-deployment.md"],
            ["ARCHITECTURE.md"],
        ):
            with self.subTest(paths=paths):
                self.assertTrue(changes_site(paths))

    def test_a_guide_runs_the_site_checks_and_no_code_checks(self):
        paths = ["docs/pipelines.md", "GLOSSARY.md"]
        self.assertTrue(changes_site(paths))
        self.assertFalse(changes_code(paths))

    def test_no_site(self):
        for paths in (
            ["internal/engine/engine.go"],
            ["docs/adr/0001-modular-monolith.md"],
            ["docs/screenshots/home.png"],
            ["AGENTS.md"],
            ["docs/design-system/mock.css"],
            ["examples/factory/pipelines/formal-verify.yaml"],
            ["internal/controlplane/web/README.md"],
        ):
            with self.subTest(paths=paths):
                self.assertFalse(changes_site(paths))


if __name__ == "__main__":
    unittest.main()
