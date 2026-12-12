"""Tells CI whether a pull request changes code or only docs.

CI runs every check unless each changed file is a doc. A pull request that changes only docs
runs the docs checks instead: the packages in scripts/docs-tests.txt, whose tests read the docs.
A push to main always runs every check.

Writes code=true or code=false to $GITHUB_OUTPUT.
"""

import os
import subprocess
import sys


def is_doc(path):
    """A file no build or test reads, except the tests in scripts/docs-tests.txt."""
    if path.startswith("docs/design-system/"):
        return False  # the web app's tests read its tokens
    if path.startswith("docs/"):
        return True
    if "/" not in path and path.endswith(".md"):
        return True  # README.md, VISION.md, GLOSSARY.md and the other root docs
    return path.endswith("/AGENTS.md")  # a module's guide


def changes_code(paths):
    """No changed files at all also counts as code, so an empty diff never skips a check."""
    return not paths or not all(is_doc(path) for path in paths)


def changed_files(base, head):
    out = subprocess.run(
        ["git", "diff", "--name-only", "-z", f"{base}...{head}"],
        check=True, capture_output=True, text=True,
    ).stdout
    return [path for path in out.split("\0") if path]


def main():
    if os.environ.get("GITHUB_EVENT_NAME") == "pull_request":
        paths = changed_files(os.environ["BASE_SHA"], os.environ["HEAD_SHA"])
        code = changes_code(paths)
        print(f"{len(paths)} changed files; {'code' if code else 'docs only'}")
    else:
        code = True
        print("not a pull request; every check runs")
    with open(os.environ["GITHUB_OUTPUT"], "a", encoding="utf-8") as output:
        output.write(f"code={'true' if code else 'false'}\n")


if __name__ == "__main__":
    sys.exit(main())
