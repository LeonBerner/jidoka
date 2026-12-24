"""Tells CI which checks a run needs.

A pull request runs the code checks unless each changed file is a doc or a file of the public site
that no test of the web app reads. Such a pull request runs the docs checks instead: the packages in
scripts/docs-tests.txt, whose tests read the docs. The site checks run beside either of them, when
a file that the site or its CI job reads changed.

The macOS, PostgreSQL, web, image and formal checks run for a pull request only when it changes what
they test. The macOS job of a pull request tests only the runner side. A pull request on top of
another one gets the same checks, for its own files. A pull request that deletes or moves a file in
internal/ or api/ runs every check, because a path rule can miss the new place. A draft pull request
never runs the macOS checks, because GitHub has few Macs. They run when it is ready. The run of each day
on main and the run before a release leave nothing out. A day without a new commit runs only the
docs checks.

Writes code, site, postgres, web and images as true or false to $GITHUB_OUTPUT, macos as the Go
packages to test there, and formal as the names of the formal checks to run.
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
EVERYTHING = {
    ".github/actions/go/action.yml", ".github/workflows/ci.yml", ".tool-versions", "go.mod", "go.sum", "scripts/ci_changes.py",
}

# The code that behaves differently on macOS: processes, sandboxes and the update of the binary.
MACOS = ("cmd/jidoka/", "internal/agentrunner/", "internal/runner/", "internal/sandbox/", "internal/updater/")

# What the macOS job of a pull request tests besides MACOS: the rest of the runner side.
MACOS_ALSO_TESTED = ("internal/cli/", "internal/config/", "internal/dockerrunner/", "internal/metrics/prometheus/")


def postgres_packages():
    """The folders whose tests the PostgreSQL job of CI runs, so that the rule and the job agree."""
    ci = (ROOT / ".github/workflows/ci.yml").read_text(encoding="utf-8")
    job = re.search(r"\n  postgres:\n(.*?)(?=\n  [a-z0-9-]+:\n)", ci, re.S)[1]
    return tuple(sorted({f"{folder}/" for folder in re.findall(r"\./([\w./-]+?)(?:/\.\.\.)?(?=\s|$)", job, re.M)}))


POSTGRES = postgres_packages()

WEB = ("docs/design-system/", "internal/controlplane/web/")

# What decides whether the binary in an image has the web app. The Linux checks build the same code
# outside an image.
IMAGES = (
    "deploy/docker/",
    "deploy/kubernetes/control-plane.Dockerfile",
    "internal/controlplane/web/index.html",
    "internal/controlplane/web/package-lock.json",
    "internal/controlplane/web/package.json",
    "internal/controlplane/web/tsconfig.app.json",
    "internal/controlplane/web/tsconfig.test.json",
    "internal/controlplane/web/vite.config.ts",
    "internal/controlplane/webapp.go",
    "scripts/check_web_app.py",
)


def macos_packages(paths):
    """The packages to test on macOS. A file for macOS outside the runner side asks for all of them."""
    tested = MACOS + MACOS_ALSO_TESTED
    if any("darwin" in path and not path.startswith(tested) for path in paths):
        return ["./..."]
    if any(path.startswith(MACOS) or "darwin" in path for path in paths):
        return [f"./{folder}..." for folder in sorted(tested)]
    return []


def changes_postgres(paths):
    return any(
        path.startswith(POSTGRES) and not path.startswith(WEB) or "/store/" in path or path.endswith(".sql")
        for path in paths
    )


def changes_web(paths):
    return any(path.startswith(WEB) for path in paths)


def changes_images(paths):
    return any(path.startswith(IMAGES) for path in paths)


FORMAL_TOOLS = {"Justfile", "scripts/tlc.sh", "scripts/verify-mutants.sh"}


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
    if FORMAL_TOOLS.intersection(paths):
        return list(checks)
    return [
        name for name, covers in checks.items()
        if any(path in covers or path.startswith(f".jidoka/verify/{name}/") for path in paths)
    ]


def full_run():
    return {
        "code": True, "site": True, "macos": ["./..."], "postgres": True, "web": True, "images": True,
        "formal": list(formal_checks()),
    }


def quiet_day():
    return dict.fromkeys(full_run(), False) | {"macos": [], "formal": []}


MOVES = ("internal/", "api/")


def pull_request(paths, deleted=(), draft=False):
    if draft:
        return pull_request(paths, deleted) | {"macos": []}
    if not paths or EVERYTHING.intersection(paths) or any(path.startswith(MOVES) for path in deleted):
        return full_run()
    return {
        "code": changes_code(paths),
        "site": changes_site(paths),
        "macos": macos_packages(paths),
        "postgres": changes_postgres(paths),
        "web": changes_web(paths),
        "images": changes_images(paths),
        "formal": changes_formal(paths),
    }


def changed_files(base, head, only=""):
    out = subprocess.run(
        ["git", "diff", "--name-only", "--no-renames", f"--diff-filter={only}", "-z", f"{base}...{head}"],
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
        base, head = os.environ["BASE_SHA"], os.environ["HEAD_SHA"]
        paths, deleted = changed_files(base, head), changed_files(base, head, only="D")
        print(f"{len(paths)} changed files, {len(deleted)} of them deleted or moved")
        needs = pull_request(paths, deleted, draft=os.environ["DRAFT"] == "true")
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
