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
3. Copy the state folder `.jidoka/` to a safe place. It holds `jobs.db` and `runner.token`.
4. Install `tsune` on each machine. Until the first release of Tsune,
   [build it from source](dev/setup.md#build-and-run-tsune).
5. Remove the old program `jidoka`.

## Move the configuration folder

The configuration folder holds `config.yaml`, `runner.yaml`, the factory and the state folder. A
runner on another machine has only `runner.yaml` and the state folder. Do these steps in each one.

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

2. Run `tsune factory upgrade`. It updates each factory file that you did not edit, and it lists
   each file that you edited.
3. Replace the old name in the settings, in the factory files that you edited and in `.gitignore`.
   The commands work on Linux and on macOS, and they skip a file that the folder does not have. The
   first one gives the state folder its new name in the rule of `.gitignore`.

   ```sh
   grep -ls --null -F .jidoka .gitignore |
     xargs -0 perl -pi -e 's#^/?\.jidoka(/\*?)?\s*$#/state/\n#; s#\.jidoka/#state/#g'
   grep -rIls --null -i jidoka config.yaml runner.yaml factory .gitignore |
     xargs -0 perl -pi -e 's/jidoka/tsune/g; s/Jidoka/Tsune/g; s/JIDOKA/TSUNE/g'
   ```

4. Read the changes with `git diff`. Put back each name that belongs to something outside Tsune.
   Examples are the handle of the bot account, a host name and the name of a database.
5. Run `tsune factory check`. It prints each problem that it finds in the factory and `config.yaml`.
6. If you want old jobs to show Tsune as the actor, change the stored name. For SQLite, run:

   ```sh
   sqlite3 state/jobs.db "
     UPDATE jobs SET merged_by = 'tsune' WHERE merged_by = 'jidoka';
     UPDATE job_entries SET author = 'tsune' WHERE author = 'jidoka';
     UPDATE job_events SET actor = 'tsune' WHERE actor = 'jidoka';"
   ```

   On PostgreSQL, run the same three statements with `psql`. Without this step, **Insights** does
   not count an old merge as a merge that Tsune did by itself.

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

3. Do the steps of [Move the configuration folder](#move-the-configuration-folder) from the start.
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

The units, the accounts and the folders have new names. Run these commands as root, in a checkout
of the repository:

```sh
systemctl disable --now jidoka-control-plane jidoka-runner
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

1. Run `su - tsune`, and do the steps of
   [Move the configuration folder](#move-the-configuration-folder) in the home of that account.
2. Run `su - tsune-runner`, and do the same steps there. A file that root makes in these homes
   stops the service, because the service cannot read it.
3. Rename the variables in `/etc/tsune/control-plane.env` and `/etc/tsune/runner.env`.
4. If an agent CLI in `/opt/tsune-agents` does not start, install it again, as
   [`scripts/setup-vm.sh`](../scripts/setup-vm.sh) does.
5. Start the services with `systemctl enable --now tsune-control-plane tsune-runner`.

### In one container

The state is in the volume that you mounted at `/data`, such as `jidoka-data`. Docker cannot rename
a volume, so keep its name in the `-v` option, or copy it to a new volume.

1. Remove the old container with `docker rm -f jidoka`. The volume stays.
2. [Build the image](docker.md#build-the-image-yourself) of Tsune.
3. Open a shell in the new image with the old volume:

   ```sh
   docker run --rm -it -v jidoka-data:/data --entrypoint bash tsune
   ```

4. In that shell, do the steps of [Move the configuration folder](#move-the-configuration-folder)
   in `/data`.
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
