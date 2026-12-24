"""Fails unless each check that scripts/ci_changes.py asked for passed, and no other check ran.

Reads the jobs that the `check` job of CI needs, as JSON, from $NEEDS.
"""

import json
import os
import sys

# The output of the `changes` job that starts each other job.
STARTED_BY = {
    "site": "site",
    "linux": "code",
    "linux-tests": "code",
    "macos": "macos",
    "postgres": "postgres",
    "web-e2e": "web",
    "images": "images",
    "formal": "formal",
}


def problems(needs):
    if needs["changes"]["result"] != "success":
        return ["Changed files did not pass"]
    # GitHub leaves an empty output out of `needs`, and only `macos` and `formal` can be empty.
    outputs = {"macos": "", "formal": ""} | needs["changes"]["outputs"]
    wanted = {job: outputs[name] not in ("", "false") for job, name in STARTED_BY.items()}
    wanted["docs"] = outputs["code"] == "false"
    found = []
    for job in sorted(needs.keys() - {"changes"}):
        want = "success" if wanted[job] else "skipped"
        if needs[job]["result"] != want:
            found.append(f"{job}: {needs[job]['result']}, want {want}")
    return found


def main():
    found = problems(json.loads(os.environ["NEEDS"]))
    for problem in found:
        print(f"::error::{problem}")
    return 1 if found else 0


if __name__ == "__main__":
    sys.exit(main())
