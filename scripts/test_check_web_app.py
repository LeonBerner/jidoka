"""Tests that no build that people get holds the placeholder page of the web app."""

import pathlib
import re
import shutil
import subprocess
import tempfile
import unittest

import check_web_app

REPO_ROOT = pathlib.Path(__file__).resolve().parent.parent

# Each file that builds a binary for people, with the number of its builds.
BUILDS = {
    "Justfile": 1,
    "deploy/docker/Dockerfile": 1,
    "deploy/kubernetes/control-plane.Dockerfile": 1,
    "docs/vm-deployment.md": 2,
    "scripts/release.sh": 1,
}
BUILD = re.compile(r"go build (?:[^\n]*\\\n)?[^\n]*\./cmd/jidoka")


class BuildTest(unittest.TestCase):
    def test_every_build_for_people_embeds_the_web_app(self):
        for name, count in BUILDS.items():
            with self.subTest(file=name):
                builds = BUILD.findall((REPO_ROOT / name).read_text(encoding="utf-8"))
                self.assertEqual(len(builds), count, builds)
                for build in builds:
                    self.assertIn("-tags webapp ", build)

    def test_no_other_file_builds_a_binary_for_people(self):
        listed = subprocess.run(
            ["git", "grep", "-lE", r"go build .*(\./cmd/jidoka|\\$)", "--", ":!*_test.go", ":!scripts/test_*.py", ":!CHANGELOG.md"],
            cwd=REPO_ROOT, check=True, capture_output=True, text=True,
        ).stdout.split()
        not_for_people = {".github/workflows/ci.yml", "docs/development.md"}
        self.assertEqual(set(listed) - not_for_people, set(BUILDS))


@unittest.skipUnless(shutil.which("go"), "needs go to build jidoka")
class PlaceholderTest(unittest.TestCase):
    def test_a_build_without_the_tag_does_not_pass(self):
        directory = pathlib.Path(tempfile.mkdtemp())
        self.addCleanup(shutil.rmtree, directory)
        jidoka = directory / "jidoka"
        subprocess.run(["go", "build", "-o", str(jidoka), "./cmd/jidoka"], cwd=REPO_ROOT, check=True)
        self.assertIn("serves the placeholder page", check_web_app.check(str(jidoka)))


if __name__ == "__main__":
    unittest.main()
