"""Tells CI which checks a pull request needs: the code checks or the docs checks, and the site checks.

CI runs the code checks unless each changed file is a doc or a file of the public site that no
test of the web app reads. Such a pull request runs the docs checks instead: the packages in
scripts/docs-tests.txt, whose tests read the docs. The site checks run beside either of them, when
a file that the site or its CI job reads changed. A push to main runs the code checks and the site
checks.

Writes code=true or code=false, and site=true or site=false, to $GITHUB_OUTPUT.
"""

import os
import subprocess
import sys

# What the site checks read outside site/, apart from the guides. The landing page shows the install
# command of README.md, the steps of the default pipeline and the logos of the harnesses.
SITE_INPUTS = {
    ".github/assets/harness-claude-light.svg",
    ".github/assets/harness-google-light.svg",
    ".github/assets/harness-openai-light.svg",
    ".github/workflows/ci.yml",
    ".tool-versions",
    "README.md",
    "docs/design-system/tokens.css",
    "examples/factory/pipelines/default.yaml",
    "scripts/ci_changes.py",
}


def is_doc(path):
    """A file no build or test reads, except the site checks and the tests in scripts/docs-tests.txt."""
    if path.startswith("docs/design-system/"):
        return False  # the web app's tests read its tokens
    if path.startswith("docs/"):
        return True
    if "/" not in path and path.endswith(".md"):
        return True  # README.md, VISION.md, GLOSSARY.md and the other root docs
    return path.endswith("/AGENTS.md")  # a module's guide


# A file of the site that a test of the web app reads: brand-mark.test.ts compares the marks.
SITE_CODE_INPUTS = {"site/public/favicon.svg"}


# The guides at the root of the repository that docs/README.md publishes.
ROOT_GUIDES = {"ARCHITECTURE.md", "GLOSSARY.md", "SECURITY.md", "VISION.md"}


def in_site(path):
    return path.startswith("site/")


def is_guide(path):
    """A Markdown file in docs/ counts even when docs/README.md does not list it, because the build
    then fails. docs/adr/ has the decisions, which the site only links to."""
    in_docs = path.startswith("docs/") and path.endswith(".md") and not path.startswith("docs/adr/")
    return in_docs or path in ROOT_GUIDES


def changes_code(paths):
    """No changed files at all also counts as code, so an empty diff never skips a check."""
    return not paths or not all(
        is_doc(path) or (in_site(path) and path not in SITE_CODE_INPUTS) for path in paths
    )


def changes_site(paths):
    return not paths or any(
        in_site(path) or is_guide(path) or path in SITE_INPUTS for path in paths
    )


def changed_files(base, head):
    out = subprocess.run(
        ["git", "diff", "--name-only", "--no-renames", "-z", f"{base}...{head}"],
        check=True, capture_output=True, text=True,
    ).stdout
    return [path for path in out.split("\0") if path]


def main():
    if os.environ.get("GITHUB_EVENT_NAME") == "pull_request":
        paths = changed_files(os.environ["BASE_SHA"], os.environ["HEAD_SHA"])
        code, site = changes_code(paths), changes_site(paths)
        print(f"{len(paths)} changed files; {'code' if code else 'no code'}, {'site' if site else 'no site'}")
    else:
        code = site = True
        print("not a pull request; every check runs")
    with open(os.environ["GITHUB_OUTPUT"], "a", encoding="utf-8") as output:
        output.write(f"code={'true' if code else 'false'}\nsite={'true' if site else 'false'}\n")


if __name__ == "__main__":
    sys.exit(main())
