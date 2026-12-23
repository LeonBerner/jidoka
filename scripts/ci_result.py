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
    "linux-tests": "tests",
    "macos": "macos",
    "postgres": "postgres",
    "web-e2e": "web",
    "images": "tests",
    "formal": "formal",
}


def problems(needs):
    if needs["changes"]["result"] != "success":
        return ["Changed files did not pass"]
    outputs = needs["changes"]["outputs"]
    wanted = {job: outputs[name] not in ("", "false") for job, name in STARTED_BY.items()}
    wanted["docs"] = outputs["code"] == "false"
    found = []
    for job in sorted(needs.keys() - {"changes"}):
        want = "success" if wanted[job] else "skipped"
        if needs[job]["result"] != want:
            found.append(f"{job}: {needs[job]['result']}, want {want}")
    if outputs["waits"] == "true":
        found.append(
            "This pull request is on top of another one. Its other checks run when its base is main. "
            "If they do not start after the merge below it, run this workflow again."
        )
    return found


def main():
    found = problems(json.loads(os.environ["NEEDS"]))
    for problem in found:
        print(f"::error::{problem}")
    return 1 if found else 0


if __name__ == "__main__":
    sys.exit(main())
