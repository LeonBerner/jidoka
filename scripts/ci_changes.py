"""Tells CI which checks a run needs.

A pull request runs the code checks unless each changed file is a doc or a file of the public site
that no test of the web app reads. Such a pull request runs the docs checks instead: the packages in
scripts/docs-tests.txt, whose tests read the docs. The site checks run beside either of them, when
a file that the site or its CI job reads changed.

The macOS, PostgreSQL, web and formal checks run for a pull request only when it changes what they
test. A pull request on top of another one runs only the Linux checks, until its base is main. The
run of each day on main and the run before a release leave nothing out. A day without a new commit
runs only the docs checks.

Writes code, tests, site, macos, postgres and web as true or false to $GITHUB_OUTPUT, waits=true for
a pull request that is not on main yet, and formal as the names of the formal checks to run.
"""

import os
import pathlib
import re
import subprocess
import sys
import time

ROOT = pathlib.Path(__file__).resolve().parent.parent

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
    if path == ".release-please-manifest.json":
        return True  # only release-please reads it, and each release pull request changes it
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


# A change of one of these can change the result of any check.
EVERYTHING = {".github/workflows/ci.yml", ".tool-versions", "go.mod", "go.sum", "scripts/ci_changes.py"}

# The code that behaves differently on macOS: processes, sandboxes and the update of the binary.
MACOS = ("cmd/jidoka/", "internal/agentrunner/", "internal/runner/", "internal/sandbox/", "internal/updater/")


def postgres_packages():
    """The folders whose tests the PostgreSQL job of CI runs, so that the rule and the job agree."""
    ci = (ROOT / ".github/workflows/ci.yml").read_text(encoding="utf-8")
    job = re.search(r"\n  postgres:\n(.*?)(?=\n  [a-z0-9-]+:\n)", ci, re.S)[1]
    return tuple(sorted({f"{folder}/" for folder in re.findall(r"\./([\w./-]+?)(?:/\.\.\.)?(?=\s|$)", job, re.M)}))


POSTGRES = postgres_packages()

WEB = ("docs/design-system/", "internal/controlplane/web/")


def changes_macos(paths):
    return any(path.startswith(MACOS) or "darwin" in path for path in paths)


def changes_postgres(paths):
    return any(
        path.startswith(POSTGRES) and not path.startswith(WEB) or "/store/" in path or path.endswith(".sql")
        for path in paths
    )


def changes_web(paths):
    return any(path.startswith(WEB) for path in paths)


def formal_checks():
    """The files that each formal check covers, from the front matter of its skill."""
    covers = {}
    for skill in sorted(ROOT.glob(".jidoka/verify/*/SKILL.md")):
        front = skill.read_text(encoding="utf-8").split("\n---\n")[0]
        listed = front.split("\ncovers:\n")[1]
        covers[skill.parent.name] = set(re.findall(r"^  - ([^#\n]+)", listed, re.M))
    return covers


def changes_formal(paths):
    checks = formal_checks()
    if any(path in ("scripts/tlc.sh", "scripts/verify-mutants.sh", "justfile") for path in paths):
        return list(checks)
    return [
        name for name, covers in checks.items()
        if any(path in covers or path.startswith(f".jidoka/verify/{name}/") for path in paths)
    ]


def full_run():
    return {
        "code": True, "tests": True, "site": True, "macos": True, "postgres": True, "web": True,
        "waits": False, "formal": list(formal_checks()),
    }


def quiet_day():
    return dict.fromkeys(full_run(), False) | {"formal": []}


def pull_request(paths, base):
    if base != "main":
        return quiet_day() | {"code": changes_code(paths), "site": changes_site(paths), "waits": True}
    if not paths or EVERYTHING.intersection(paths):
        return full_run()
    code = changes_code(paths)
    return {
        "code": code,
        "tests": code,
        "site": changes_site(paths),
        "macos": changes_macos(paths),
        "postgres": changes_postgres(paths),
        "web": changes_web(paths),
        "waits": False,
        "formal": changes_formal(paths),
    }


def changed_files(base, head):
    out = subprocess.run(
        ["git", "diff", "--name-only", "--no-renames", "-z", f"{base}...{head}"],
        check=True, capture_output=True, text=True,
    ).stdout
    return [path for path in out.split("\0") if path]


def new_commits(hours):
    out = subprocess.run(["git", "log", "-1", "--format=%ct"], check=True, capture_output=True, text=True).stdout
    return time.time() - int(out) < hours * 3600


def output(value):
    if isinstance(value, list):
        return " ".join(value)
    return "true" if value else "false"


def main():
    event = os.environ.get("GITHUB_EVENT_NAME")
    if event == "pull_request":
        paths = changed_files(os.environ["BASE_SHA"], os.environ["HEAD_SHA"])
        print(f"{len(paths)} changed files, on top of {os.environ['BASE_REF']}")
        needs = pull_request(paths, os.environ["BASE_REF"])
    elif event == "schedule" and not new_commits(hours=26):  # GitHub can start a run late
        needs = quiet_day()
    else:
        needs = full_run()
    lines = [f"{name}={output(value)}" for name, value in needs.items()]
    print("\n".join(lines))
    with open(os.environ["GITHUB_OUTPUT"], "a", encoding="utf-8") as out:
        out.write("\n".join(lines) + "\n")


if __name__ == "__main__":
    sys.exit(main())
