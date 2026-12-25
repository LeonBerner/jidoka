"""Measures how far a change spreads: the production files and the modules that a commit touches.

It reads the feat and fix commits of the current branch in a range of dates. A module is the folder of
a file, unless --layout names a map. scripts/target-layout.txt maps the code of today to the layout of
ADR 0032, so the script can measure that layout before the code moves.

    python3 scripts/measure_spread.py --since 2026-12-10 --until 2026-12-23
    python3 scripts/measure_spread.py --since 2026-12-10 --until 2026-12-23 --layout scripts/target-layout.txt

A map has one "<module> <pattern>" on each line, and the first pattern that matches a path wins. A file
of the module "-" has no place in the layout, so the script leaves it out.
"""

import argparse
import fnmatch
import math
import pathlib
import re
import statistics
import subprocess
import sys

SOURCE = re.compile(r"^(api|cmd|internal|web)/.*\.(go|proto|sql|ts|tsx)$")

NOT_PRODUCTION = re.compile(
    "|".join(
        [
            # Generated code.
            r"\.pb\.go$",
            r"\.connect\.go$",
            r"\.gen\.go$",
            r"/internal/(sqlitedb|postgresdb)/",
            r"web/src/gen/",
            r"web/dist/",
            # Tests, and the code that only tests and tools use.
            r"_test\.go$",
            r"\.test\.tsx?$",
            r"/e2e/",
            r"test-fixtures",
            r"^web/src/testing/",
            r"/gallery",
            r"^internal/(archtest|fake\w+|splittest|testkit|tools)/",
            r"/(databasetest|enginetest|forgetest|jobstest|storetest|trackertest)/",
            r"^api/runner/(conformance|sdk/example)/",
        ]
    )
)

CONVENTIONAL = re.compile(r"^(feat|fix)(\([^)]*\))?!?: ")


def is_production(path):
    return bool(SOURCE.match(path)) and not NOT_PRODUCTION.search(path)


def folder(path):
    """The module of a file in the layout of today."""
    if path.startswith(("internal/controlplane/web/", "web/")):
        return "web"
    return re.sub(r"/(queries|migrations)$", "", path.rpartition("/")[0])


def read_layout(text):
    """Returns a function from a path to its module in the map, or None for a path that no line names."""
    lines = [line.split() for line in text.splitlines() if line.strip() and not line.startswith("#")]

    def module(path):
        return next((name for name, pattern in lines if fnmatch.fnmatchcase(path, pattern)), None)

    return module


def read_commits(log):
    """Yields the type and the files of each feat and fix commit in the output of git log."""
    for entry in log.split("\0")[1:]:
        subject, _, files = entry.partition("\n")
        if match := CONVENTIONAL.match(subject):
            yield match[1], [path for path in files.splitlines() if path]


def spread(commits, module):
    """Returns the file counts and the module counts of the commits of each type, and the unmapped paths."""
    counts, unmapped = {}, set()
    for kind, paths in commits:
        modules = {path: module(path) for path in paths if is_production(path)}
        unmapped |= {path for path, name in modules.items() if name is None}
        touched = [name for name in modules.values() if name != "-"]
        if touched:
            files, spans = counts.setdefault(kind, ([], []))
            files.append(len(touched))
            spans.append(len(set(touched)))
    return counts, unmapped


def percentile(values, share):
    return sorted(values)[math.ceil(share * len(values)) - 1]


def report(counts):
    lines = [f"{'type':<6}{'commits':>8}  {'touched':<9}{'median':>7}{'mean':>7}{'p90':>6}"]
    for kind, (files, spans) in sorted(counts.items()):
        for name, values in (("files", files), ("modules", spans)):
            lines.append(
                f"{kind:<6}{len(values):>8}  {name:<9}{statistics.median(values):>7g}"
                f"{statistics.mean(values):>7.1f}{percentile(values, 0.9):>6}"
            )
    return "\n".join(lines)


def git_log(since, until):
    command = ["git", "log", "--no-merges", "--find-renames", "--name-only", "--format=%x00%cs %s"]
    log = subprocess.run(command, check=True, capture_output=True, text=True).stdout
    entries = [entry.partition(" ") for entry in log.split("\0")[1:]]
    return "".join("\0" + rest for date, _, rest in entries if since <= date <= until)


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--since", required=True, help="the first day, as YYYY-MM-DD")
    parser.add_argument("--until", required=True, help="the last day, as YYYY-MM-DD")
    parser.add_argument("--layout", type=pathlib.Path, help="a map from path to module")
    options = parser.parse_args()

    module = read_layout(options.layout.read_text()) if options.layout else folder
    counts, unmapped = spread(read_commits(git_log(options.since, options.until)), module)
    if unmapped:
        sys.exit("The layout has no module for:\n" + "\n".join(sorted(unmapped)))
    if not counts:
        sys.exit("No feat or fix commit in this range touches a production file.")
    print(report(counts))


if __name__ == "__main__":
    main()
