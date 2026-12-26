# Move an installation from Jidoka

Tsune had the name Jidoka until version `0.9.0`. Tsune reads no old name, so an installation of
Jidoka does not continue by itself. Use this page once, to move one installation with its database
and its tokens.

## Prepare the move

**Caution:** Finish or cancel each job before you stop Jidoka. A job on a `jidoka/<job id>` branch
does not continue, and Tsune does not resume its workflow.

1. Finish or cancel each job. Wait until the groups **Needs a person** and **On the line** are
   empty.
2. Stop the control plane and each runner.
3. If Jidoka uses PostgreSQL, back up the database. The copy in the next section does not hold it.
4. Install `tsune` on each machine. Until the first release of Tsune,
   [build it from source](dev/setup.md#build-and-run-tsune).
5. Remove the old program `jidoka`.

## Move the configuration folder

The configuration folder holds `config.yaml`, `runner.yaml`, the factory and the state folder. A
runner on another machine has only `runner.yaml` and the state folder. Do these steps in each one. For a
folder with no `factory/`, skip each step about the factory.

If a file that a step changes is a link, do the step for the file that the link names. `perl` replaces a
link with a file, and leaves the file that the link names as it was.

### Copy the folder

**Caution:** Stop the control plane and each runner before you make the copy, or the copy of the database
can be incomplete. The copy also holds the tokens, so keep it in a private place.

1. In the configuration folder, copy everything to a new folder outside it. Give the copy of each
   configuration folder a name of its own.

   ```sh
   mkdir -m 700 ../jidoka-copy && cp -RL . ../jidoka-copy
   ```

   Only you can open the new folder. If it exists, the command copies nothing, so it cannot replace an
   earlier copy.
2. Compare the copy with the folder:

   ```sh
   diff -r . ../jidoka-copy
   ```

   The command prints nothing when the copy is complete. It can also name a link to a file that does not
   exist, which `cp` cannot copy.
3. If the copy stopped in the middle or is not complete, delete `../jidoka-copy`. Then start again with
   step 1.

Do step 3 only before you go on. After a later step, the folder and the copy differ, so keep the copy.

The copy must stay when the machine or the container restarts. The parts about
[a VM](#on-a-vm-with-systemd) and [a container](#in-one-container) name a place for it. If
`server.factory` in `config.yaml` names a folder outside the configuration folder, copy that folder too.

### Rename the state folder

**Caution:** Do not skip this step. A later step changes the name in `.gitignore`. If the state folder
still has the old name then, git does not ignore it. The next commit can then hold the database and the
tokens.

If the folder is also a connected repository, its `.jidoka/` holds files of that repository too, such as
`verify/` and `merge-policy.md`. First move only these to `.tsune/` with `git mv`.

1. Rename the state folder in the settings and on the disk, and hide it from git:

   ```sh
   if [ ! -e .jidoka ]; then
     echo 'There is no .jidoka here. If you did this step before, go on with the next one.'
   elif [ -e state ]; then
     echo 'Both .jidoka and state exist, so nothing changed.'
   else
     grep -ls --null -F .jidoka/ config.yaml runner.yaml |
       xargs -0 perl -pi -e 's#\.jidoka/#state/#g' &&
       mv .jidoka state && echo '*' > state/.gitignore
   fi
   ```

   If both folders exist, read [If a state folder exists already](#if-a-state-folder-exists-already).

### Delete the factory files that nobody edited

`jidoka init` copied the built-in factory files into `factory/`. Tsune keeps these files in the program,
and a copy in `factory/` stops the updates of its file. So delete each copy that nobody edited. The
file `factory/manifest.yaml` has a hash of each copy, which tells an edited file from an unedited one.

If `server.factory` names another folder, write that name in place of
`factory` in each command that reads or deletes factory files.

1. Write the list of the unedited copies to `unedited.txt`:

   ```sh
   sed -nE 's#^ *((agents|pipelines|prompts|scripts|skills)/[A-Za-z0-9_/-]+[.][a-z]+): sha256:([0-9a-f]{64})$#\3  factory/\1#p' factory/manifest.yaml |
     shasum -a 256 -c |
     sed -nE '/\/(formal-verify|lessons|score)/d; s/: OK$//p' > unedited.txt
   ```

   `shasum` prints a warning about the files that you edited or deleted. The list leaves them out, and it
   leaves out `formal-verify`, `lessons` and `score`, because Tsune has no built-in file for these.
2. Read `unedited.txt`. If you want to keep a file, delete its line.
3. If the list is empty or short, and you did not edit the missing files, stop here. Something is wrong
   with the manifest or with `shasum`. Keep the manifest and the files, and find the cause first.
4. Delete the files of the list:

   ```sh
   tr '\n' '\0' < unedited.txt | xargs -0 rm -fv
   ```

5. Remove the line `factory: factory` from `config.yaml`:

   ```sh
   perl -ni -e 'print unless /^ +factory: factory\s*$/' config.yaml
   ```

A folder that `config.yaml` names must exist, and git keeps no empty folder. So with that line, a fresh
clone of a folder with no edited files does not start. Without the line, Tsune still reads `factory/` when
it exists. If the line names another folder that is now empty, or has a comment, delete it by hand.

### Change the old name

1. Replace the old name in the settings, in the factory files that remain and in `.gitignore`.
   The commands work on Linux and on macOS, and they skip a file that the folder does not have. The
   first one gives the state folder its new name in the rule of `.gitignore`.

   ```sh
   grep -ls --null -F .jidoka .gitignore |
     xargs -0 perl -pi -e 's#^/?\.jidoka(/\*?)?\s*$#/state/\n#; s#\.jidoka/#state/#g'
   grep -rIls --null -i jidoka config.yaml runner.yaml factory .gitignore |
     xargs -0 perl -pi -e 's/jidoka/tsune/g; s/Jidoka/Tsune/g; s/JIDOKA/TSUNE/g'
   ```

2. Read the changes with `git diff`. Put back each name that belongs to something outside Tsune.
   Examples are the handle of the bot account, a host name and the name of a database.
3. If you want old jobs to show Tsune as the actor, change the stored name. For SQLite, run:

   ```sh
   sqlite3 state/jobs.db "
     UPDATE jobs SET merged_by = 'tsune' WHERE merged_by = 'jidoka';
     UPDATE job_entries SET author = 'tsune' WHERE author = 'jidoka';
     UPDATE job_events SET actor = 'tsune' WHERE actor = 'jidoka';"
   ```

   On PostgreSQL, run the same three statements with `psql`. Without this step, **Insights** does
   not count an old merge as a merge that Tsune did by itself.

### Check the result

1. Check that `.jidoka/` is gone and that `state/` has the files of the old folder, such as `jobs.db`. On
   another machine with only a runner, it has no `jobs.db`.
2. Run `git status` before you commit. If it shows `.jidoka/` or `state/`, do not commit. Rename the
   folder, or add `/state/` to `.gitignore`.
3. Run `tsune setup check`. It prints each problem that it finds in the factory and `config.yaml`.
   In a folder with only `runner.yaml`, skip this step and the next four.
4. Run `tsune setup diff`. It shows how each file in `factory/` differs from the built-in one.
   A file that you edited can also differ where the built-in one changed since your copy.
5. If a file in the diff has no change of yours, it is an old copy. Delete it.
6. Look at the new files that the command lists. The files of `formal-verify`, `lessons` and `score` are
   there, because Tsune has no built-in file for them. Delete one of these only if no job uses it.
7. When each file in the diff has a change of yours, delete the manifest and the list:

   ```sh
   rm factory/manifest.yaml unedited.txt
   ```

8. Keep the copy until Tsune ran a few jobs. Then delete it, because it holds the database and the tokens.

### If a state folder exists already

`.jidoka` holds your old jobs. `state` can be from a Tsune that you started before the move, or a folder of
your own. If it is your own, use another folder for the configuration.

If it is from Tsune, put it aside and keep it for now:

1. Stop Tsune.
2. Rename the folder:

   ```sh
   if [ ! -e .jidoka ] || [ ! -e state ]; then
     echo 'Nothing changed. You did this step before.'
   elif [ -e state-before-move ]; then
     echo 'Nothing changed. Give state-before-move another name, and run this again.'
   else
     mv state state-before-move
   fi
   ```

3. Do the step of [Rename the state folder](#rename-the-state-folder) again, and go on from there.
4. If you ran `tsune init` or the container before the move, replace the runner token `local`. The next part
   says how.
5. When Tsune shows your old jobs and a runner is online, delete `state-before-move`. It holds tokens, and each
   job that you started before the move.

An early `tsune init` made the old runner token with the name `local` stop working. A runner token with another
name still works, so keep it. `tsune token list` shows the names. To replace the token `local`:

1. Go to the folder of the control plane.
2. Delete `state/runner.token` there, and run `tsune init`.
3. If the runner has another home or another machine, copy the new token to `state/runner.token` there.

## Rename the environment variables

1. Rename each variable that starts with `JIDOKA_`, so that it starts with `TSUNE_`. The rest of
   the name stays.
2. Look in each place that sets a variable. These are a shell profile, an environment file of a
   service, a `docker run` command, a manifest and a CI workflow.

## Move the access of other agents

A coding agent outside Tsune can read repositories as its owner, as
[Repository access for other agents](other-agents.md) says. Without these steps, each `git fetch`
of that agent fails. Do them as the user of the agent.

1. Move the folder that holds the token:

   ```sh
   mv ~/.config/jidoka ~/.config/tsune
   ```

2. In `~/.gitconfig`, change each `helper` line that names `jidoka` to this line:

   ```ini
   helper = !tsune forge credential --token-file ~/.config/tsune/agent.token
   ```

## Move the services

### On a VM with systemd

The units, the accounts and the folders have new names. Run the commands of the first two steps as
root, in a checkout of the repository.

1. Stop the services, and copy the home of each account:

   ```sh
   systemctl disable --now jidoka-control-plane jidoka-runner
   mkdir -m 700 /root/jidoka-copy && cp -RL /home/jidoka/. /root/jidoka-copy
   mkdir -m 700 /root/jidoka-runner-copy && cp -RL /home/jidoka-runner/. /root/jidoka-runner-copy
   diff -r /home/jidoka /root/jidoka-copy
   diff -r /home/jidoka-runner /root/jidoka-runner-copy
   ```

   `diff` prints nothing when the copies are complete. Go on only then, as
   [Copy the folder](#copy-the-folder) says.
2. Rename the units, the accounts and the folders:

   ```sh
   rm /etc/systemd/system/jidoka-control-plane.service /etc/systemd/system/jidoka-runner.service
   usermod --login tsune --home /home/tsune --move-home jidoka
   groupmod --new-name tsune jidoka
   usermod --login tsune-runner --home /home/tsune-runner --move-home jidoka-runner
   groupmod --new-name tsune-runner jidoka-runner
   mv /etc/jidoka /etc/tsune
   mv /opt/jidoka-agents /opt/tsune-agents
   install -m 0644 deploy/systemd/tsune-control-plane.service deploy/systemd/tsune-runner.service \
     /etc/systemd/system/
   systemctl daemon-reload
   ```

3. Run `su - tsune`. In the home of that account, do the steps from
   [Rename the state folder](#rename-the-state-folder) to [Check the result](#check-the-result).
4. Run `su - tsune-runner`, and do the same steps there. A file that root makes in these homes
   stops the service, because the service cannot read it.
5. Rename the variables in `/etc/tsune/control-plane.env` and `/etc/tsune/runner.env`.
6. If an agent CLI in `/opt/tsune-agents` does not start, install it again, as
   [`scripts/setup-vm.sh`](../scripts/setup-vm.sh) does.
7. Start the services with `systemctl enable --now tsune-control-plane tsune-runner`.

### In one container

The state is in the volume that you mounted at `/data`, such as `jidoka-data`. Docker cannot rename
a volume, so keep its name in the `-v` option, or copy it to a new volume.

1. Remove the old container with `docker rm -f jidoka`. The volume stays.
2. [Build the image](docker.md#build-the-image-yourself) of Tsune.
3. Open a shell in the new image with the old volume, and with a new volume for the copy:

   ```sh
   docker run --rm -it -v jidoka-data:/data -v jidoka-copy:/copy --entrypoint bash tsune
   ```

4. In that shell, do the steps of [Move the configuration folder](#move-the-configuration-folder)
   in `/data`. In the commands of [Copy the folder](#copy-the-folder), write `/copy/data` in place of
   `../jidoka-copy`, because `/` goes away with the container.
5. Start the container as [Run Tsune in one container](docker.md#start-tsune) says, with the old
   volume and the new variable names.

### Docker and Kubernetes runners

- **Docker runner.** Change `docker.image` in `runner.yaml` to an image of Tsune. The runner keeps
  no state in a container.
- **Kubernetes.** The namespaces, the volume claim, the secrets and the deployments have new names
  that start with `tsune`. Install them as [Runners](runners.md#add-a-kubernetes-runner) says. Copy
  the state from the old volume claim `jidoka-state` to the new claim `tsune-state` before you
  delete the old namespaces. The files go into `state/` there, and `state/.gitignore` gets the line `*`.

## Change each connected repository

Tsune reads the checks, the setup and the merge policy from `.tsune/` in the repository.

1. Rename the folder with `git mv .jidoka .tsune`.
2. Replace the old name in its files, in `.gitignore` and in each workflow that names it. The
   commands are now `tsune`, and the variables start with `TSUNE_`.
3. Merge the change to the default branch before you start a job. Tsune reads the merge policy from
   the base branch.
4. Delete each branch that starts with `jidoka/`, and close its pull request. Tsune makes branches
   with the name `tsune/<job id>`.
5. If you use GitHub Issues or Forgejo issues, rename the trigger label from `jidoka` to `tsune`.
   On GitHub, run `gh label edit jidoka --name tsune --repo owner/name`.

## Check the GitHub App

Tsune finds the App by its ID and its key, so the App works with its old name.

- **The name of the App.** If the App has the old name, you can rename it in its settings on
  GitHub. Its bot account then gets a new login, and Tsune reads the login at the next start.
- **The callback URL.** If the host name of the control plane changes, change `server.public_url`.
  Then change the callback URL of the App to the new `<public_url>/auth/github/callback`.
- **The key file.** It moved with the state folder. Check that `private_key_file` in `config.yaml`
  names `state/github-app.pem`.

## Start Tsune

1. Start the control plane and each runner.
2. Sign in again. The session cookie has a new name, so each old session ends. The tokens still
   work.
3. Check that the old jobs are in the list, and that each runner is online on **Runners**.
4. Start one job in each connected repository, and let it run to its merge.

## What changed

| Thing | Old | New |
| --- | --- | --- |
| Program | `jidoka` | `tsune` |
| State folder | `.jidoka/` | `state/` |
| Folder in a repository | `.jidoka/` | `.tsune/` |
| Variables | `JIDOKA_*` | `TSUNE_*` |
| Branch of a job | `jidoka/<job id>` | `tsune/<job id>` |
| Screenshots | `refs/jidoka/screenshots/<job id>` | `refs/tsune/screenshots/<job id>` |
| Trigger label | `jidoka` | `tsune` |
| Units | `jidoka-control-plane.service`, `jidoka-runner.service` | `tsune-control-plane.service`, `tsune-runner.service` |
| Accounts on a VM | `jidoka`, `jidoka-runner` | `tsune`, `tsune-runner` |
| Images | `ghcr.io/leonberner/jidoka*` | `ghcr.io/leonberner/tsune*` |
| API | `/api/jidoka.v1.*` | `/api/tsune.v1.*` |
| Metrics | `jidoka_*` | `tsune_*` |
| Go module | `github.com/LeonBerner/jidoka` | `github.com/LeonBerner/tsune` |

## Limits

- Tsune does not know a comment that Jidoka posted as its own. It reads such a comment as the
  comment of a person.
- A dashboard, an alert or a script that uses an old metric name or an old API path stops. Change
  each one by hand. [`deploy/monitoring`](../deploy/monitoring) has the new dashboard and alerts.
- The screenshots of an old job stay at `refs/jidoka/screenshots/<job id>`. Tsune looks at
  `refs/tsune/screenshots/<job id>`, so it shows none for that job.
- If you run an old job again, it works on a new branch `tsune/<job id>` and opens a new pull
  request.
- A checkout of the Tsune repository can hold a `.jidoka/` folder of its own. Git shows that folder
  as untracked after this change, so move it to `.tsune/` first. `just local` now uses
  `../tsune-dev`, not `../jidoka-dev`.
- The versions start again at `0.1.0`. `tsune update` installs no release of Jidoka.
