# Find the job behind a line

`tsune blame` says which job each line of a file came from, and why that job ran. It works for
code that merged through a job's pull request, with a merge commit, a squash or a rebase.

## Ask about a file

1. Go to a clone of the repository that has its full history. In a shallow clone, run
   `git fetch --unshallow` first.
2. Set `TSUNE_URL` and `TSUNE_TOKEN`. A token with the `read` scope is enough. For a
   control plane with SQLite that runs from `~/.tsune` on this machine, the command needs neither.
3. Run the command:

   ```console
   $ tsune blame -L 40,60 internal/upload/retry.go
   40-52  j_cc205867de0efc0e  #31  Retry a failed upload
   53-60  no job found

   j_cc205867de0efc0e
     Link:         https://tsune.example.com/#/jobs/j_cc205867de0efc0e
     Pull request: https://github.com/owner/name/pull/31
     Started by:   ana on 2026-11-22
     Pipeline:     default
     Agents:       claude opus, codex
     Route:        Bug fix: The upload fails on a slow line.
     Cost:         $1.92
     Request:
       Retry a failed upload three times before the job fails.
   ```

## What the answer means

- **A job.** The pull request of that job brought the line in. People can push to that pull request
  too, so the answer does not say that an agent wrote the line.
- **No job found.** Tsune knows no job for the commit. That does not say that a person wrote the
  line. [Lines with no job](#lines-with-no-job) gives the reasons.
- **Not committed yet.** The line is a change in your clone.

If the control plane or the forge does not answer, the command fails. It never says "no job found"
for that reason. It also fails, with exit code 3, when the repository has no job that you can read.

An old job still shows its request, agents, route and cost. [Retention](configuration.md#retention)
says when Tsune deletes the output and the activity of its runs.

## Flags

| Flag | Default | Meaning |
| --- | --- | --- |
| `-L`, `--lines` | every line | Only these lines, in a form that `git blame -L` takes, such as `40,60`. You can repeat it |
| `--json` | off | Print the answer as JSON |
| `--repo` | the repository that `origin` names | The repository, as `owner/name`, or `host/owner/name` on a forge other than GitHub. In the clone of a fork, name the repository that has the jobs |
| `--url` | `$TSUNE_URL`, or the control plane that runs from `~/.tsune` or from the directory of `--config` | The URL of the control plane |
| `--token` | `$TSUNE_TOKEN`, or [the token for the commands on this machine](people.md#the-token-for-the-commands-on-this-machine) | The token for the control plane |

The JSON has these fields:

| Field | Value |
| --- | --- |
| `repository` | The repository that the command asked about |
| `file` | The file, as you named it |
| `lines` | Ranges of lines, each with its `start`, `end` and `commit`, and the `pullRequests` of jobs that brought the commit in. `commit` is `null` for lines that are not committed yet |
| `jobs` | Each job once, as [`FindJobsByCommit`](run-api.md#find-the-jobs-behind-commits) returns it |

A pull request and a job have their zero values and empty lists too. [Commands](commands.md#exit-codes)
has the exit codes and the form of an error.

## Ask from a bot

A bot runs `git blame --porcelain` in its own clone, then sends the commits to the
[run API](run-api.md#find-the-jobs-behind-commits). An agent in a job cannot ask, because a step
gets no token for the control plane.

## Lines with no job

The command finds no job in these cases:

- Someone pushed the commit to the branch with no pull request.
- No job opened the pull request.
- Someone deleted the job.
- The job ran again later, and a later pull request of it merged or closed too. Tsune keeps only
  the numbers of the last two pull requests of a job.
- The commit is on Forgejo and is hard to find there, as the next section says.

## How it works

`git blame` runs in your clone, so the control plane needs no clone. The control plane asks the
forge for the merged pull requests of each commit, then finds the jobs that recorded them.

GitHub knows the pull request of each commit. Forgejo knows only the last commit of each merge. For
another commit, Tsune reads the newest 1,000 commits of the default branch and searches them for
the merge that brought the commit in. On Forgejo, Tsune therefore finds no job for these commits:

- an older commit inside a merged branch, or one from the middle of a rebase
- such a commit on a branch other than the default one
- a commit that is more than 50 commits before the end of its rebase

A Forgejo server can set `MAX_RESPONSE_ITEMS` below 50. Tsune then reads fewer commits.
