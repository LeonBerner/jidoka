# GitHub App

A GitHub App gives each run its own short-lived token, so no long-lived GitHub token sits on the
control plane or the runners. The control plane holds the app's private key. For each run, it makes
a token that reaches only the job's repository, and GitHub stops accepting that token after one
hour. Use the app for every repository on github.com. A prompt injection in one repository can then
write only to that repository, and only for the rest of that run.

## Set it up

Setup takes about ten minutes. Sign in to GitHub as the account that owns the repositories, or as an
owner of their organization.

### 1. Create the app

The link in step 1 fills in the form with no webhook, the [permissions](#token-permissions) and
private installation. GitHub does not always apply every value from a link, so check that the form
has these values before you create the app:

| Field | Value |
| --- | --- |
| Webhook | **Active** is cleared. Tsune does not use app webhooks, so nothing has to reach your host from the internet |
| Repository permissions | Exactly the six in [Token permissions](#token-permissions). Every other permission is **No access** |
| Organization and account permissions | **No access**, all of them |
| Where can this GitHub App be installed? | **Only on this account** |

1. Open this link:

   ```text
   https://github.com/settings/apps/new?name=tsune-yourname&url=https://github.com/LeonBerner/tsune&webhook_active=false&public=false&contents=write&pull_requests=write&issues=write&checks=read&statuses=read&actions=read
   ```

   For an organization, open **Settings > Developer settings > GitHub Apps > New GitHub App** in the
   organization. Fill in the same values by hand.
2. Change `tsune-yourname` to a name of your own. App names are unique across GitHub. Pull
   requests and comments show the name as `tsune-yourname[bot]`.
3. Check the form against the table above.
4. Select **Create GitHub App**.
5. Write down the **App ID** at the top of the next page.

### 2. Make a private key

1. On the app's page, under **Private keys**, select **Generate a private key**. Your browser
   downloads a `.pem` file.
2. If the folder `~/.tsune/state` does not exist, make it. The last command hides everything in it from
   git:

   ```sh
   mkdir -p -m 700 ~/.tsune ~/.tsune/state && echo '*' > ~/.tsune/state/.gitignore
   ```

3. Move the key into that folder. Make it readable only by the user that runs the control plane:

   ```sh
   mv ~/Downloads/tsune-yourname.*.private-key.pem ~/.tsune/state/github-app.pem
   chmod 600 ~/.tsune/state/github-app.pem
   ```

   For a [VM](vm-deployment.md), copy the key over, give it to the `tsune` user, and delete the
   downloaded copy:

   ```sh
   scp ~/Downloads/tsune-yourname.*.private-key.pem VM_HOST:/home/tsune/.tsune/state/github-app.pem
   ssh VM_HOST 'chown tsune:tsune /home/tsune/.tsune/state/github-app.pem && chmod 600 /home/tsune/.tsune/state/github-app.pem'
   rm ~/Downloads/tsune-yourname.*.private-key.pem
   ```

### 3. Install it on your repositories

Do not choose **All repositories**. Anyone with the key can make tokens for every repository that
the app is installed on.

1. Select **Install App** in the app's sidebar.
2. Select **Install** next to your account.
3. Choose **Only select repositories**, and pick the repositories that Tsune works on.
4. Select **Install**.

### 4. Tell Tsune

1. Add the app to `config.yaml`:

   ```yaml
   github:
     handle: tsune-bot
     repositories: [owner/name]
     app:
       id: 123456
       private_key_file: state/github-app.pem
   ```

   Install the app on every repository in `repositories`, home repositories included.
2. Restart the control plane. It reads the key at startup, and stops with an error if it cannot
   use the key. On a VM:

   ```sh
   systemctl restart tsune-control-plane tsune-runner
   ```

### 5. Check it works

1. Open **Settings** in the web app. **Integrations → GitHub** shows the app's bot account, and warns
   about default branches with no protection.
2. Open **Projects** in Settings. It flags each project that the app is not installed on.
3. Start a job on one of the repositories, from the web app's **New job** form or the
   [run API](run-api.md). If the checkout step succeeds, the app works.

If the job fails before any step runs, its page says why:

| Message | Fix |
| --- | --- |
| `the GitHub App is not installed on owner/name` | Install the app on that repository, as in step 3 |
| `GitHub replied 422: The permissions requested are not granted to this installation` | The app or its installation is missing a permission. [Change the app's permissions](#change-the-apps-permissions) |

You can add more projects on Settings → Projects, with no restart. Install the app on each one
first.

## Read the key from a password manager

The control plane can run a command that prints the key, so no key file sits on the disk. This
example uses the 1Password CLI, `op`. Any program that prints the key works.

**Warning:** Give the 1Password service account read access to one vault that holds only this key.
Anyone who gets the token of the account can read every vault that the account can read.

1. Save the `.pem` file from GitHub in 1Password as a file attachment. Do not import it as an SSH
   key, because Tsune does not read the OpenSSH format.
2. Set `OP_SERVICE_ACCOUNT_TOKEN` in the environment of the control plane. On a VM, put it in
   `/etc/tsune/control-plane.env`.
3. In `config.yaml`, replace `private_key_file` with the command:

   ```yaml
   github:
     app:
       id: 123456
       private_key_command: [op, read, "op://vault/item/github-app.pem"]
   ```

4. Restart the control plane.
5. When the app works, delete the key file.

The command follows these rules:

- **When it runs.** The control plane runs it one time at startup, and one time at each
  `tsune reload`. It keeps the key in memory only. If the command fails at startup, the control
  plane stops. If it fails at a reload, the control plane keeps the old key.
- **No shell.** The list is the program and its arguments. Tsune expands no `~`, `$VARIABLE` or
  pipe. For these, name a script.
- **Where it runs.** It runs in the folder of `config.yaml`, with the environment of the control
  plane. It gets no standard input, so do not use a command that asks for a password.
- **Limits.** It must finish in 20 seconds, and print only the key.
- **Who can change it.** Whoever can write `config.yaml` can name another command and reload. That
  command can read the environment of the control plane, such as `OP_SERVICE_ACCOUNT_TOKEN`. Run
  other agents as an OS user that cannot write the file.
- **Errors.** Tsune reports the exit status, and never what the command printed. To see its
  output, run it by hand.

## Keep the app off every bypass list

Tsune merges with the app's token. If the app can bypass a rule, it can merge a pull request
without the review or check that the rule asks for. This holds whoever asked for the merge. Never
add Tsune's app to the **Bypass list** of a ruleset. Never add it to the people and apps that a
branch protection rule lets past its requirements.

1. In each repository, open **Settings > Rules > Rulesets**, and remove the app from every bypass
   list.
2. In each repository, open **Settings > Branches**, and remove the app from every rule's
   exceptions.
3. Do the same for the organization's rulesets.

## Change the app's permissions

A change to the app's permissions does not change the installations that exist. GitHub first asks
the account that installed the app to accept the change. Until then, tokens keep the old
permissions, and Tsune's request fails with the `422` above.

1. Open the app's settings, then **Permissions & events**.
2. Set the permissions in [Token permissions](#token-permissions), and select **Save changes**.
3. Open [Installed GitHub Apps](https://github.com/settings/installations), or the organization's
   **Settings > GitHub Apps**.
4. Select **Configure** next to the app.
5. Accept the new permissions in the banner at the top of the page.

## Token permissions

Tsune asks GitHub for exactly these permissions on the token for the job's repository
(`internal/githubapp/app.go`). The app must have all of them, or GitHub refuses the token and the
job fails.

| Permission | Access | Used for |
| --- | --- | --- |
| Contents | Read and write | Clone and push the job's branch |
| Pull requests | Read and write | Open and update the pull request, and track it after the run |
| Issues | Read and write | Read issues, post comments and set an issue's status |
| Checks | Read | Read CI results on the pull request, and a failed check's annotations |
| Commit statuses | Read | Read CI results that use statuses |
| Actions | Read | Read workflow run status for `gh pr checks`, and a failed job's log |
| Metadata | Read | Always granted by GitHub |

Each run can get more tokens from the same app, each with fewer permissions:

| Token | Reaches | Permissions |
| --- | --- | --- |
| The run's token | The job's repository | The table above |
| The agents' token | The job's repository | Each of the first six at **Read**, and nothing more |
| The home token | The project's [home repository](home-repository.md) | **Contents: Read** alone |
| A projects token | The [projects](home-repository.md#the-projects-of-a-home-repository) of one owner, for a run in a home repository | **Contents: Read** alone |
| The rerun token | The job's repository, for one rerun of a check | **Actions: Read and write** alone |

No token can change workflow files, settings, secrets, branch protection or any other repository.
GitHub refuses a push that changes `.github/workflows/`, because the app has no Workflows
permission.

### Running a check again

Give the app **Actions: Read and write** to let [PR Steward](pr-steward.md#check-causes) run a
flaky or cancelled GitHub Actions job again. That permission also lets a token cancel runs and start
workflows, so no run's token ever has it. Only the control plane asks for it, in a token of its own
for each rerun, with nothing else in it. An app without the permission works as before. GitHub
refuses the rerun token, and the pull request stays open for a person, with the reason.

## How it works

The runner gives the run's token to the steps in place of its own `GH_TOKEN`. A run whose project
has a [home repository](home-repository.md) gets the home token too. A run in a home repository gets
one projects token for each owner of the projects that it may read.

A run's agents get only the agents' token. GitHub refuses a push, a comment or a merge from an
agent, whichever way the agent makes it. Only Tsune's own commands in `run:` steps, such as
`tsune push` and `tsune pr open`, hold the token that writes. An agent that a prompt injection
steers cannot write at all, short of reading that token from the script that started it.
[Which token an agent gets](credentials.md#which-token-an-agent-gets) has the detail.

The control plane makes its own GitHub calls with tokens from the same app, with the same
permissions. Such calls find a job's pull request and post comments. The control plane reuses each
token until ten minutes before it expires.

Runs commit as the app's bot account, such as `tsune-yourname[bot]`. GitHub shows the app as the
author of every commit, pull request, comment and merge. Tsune looks up the account from the app
the first time that a run starts.

Runners do not need `GH_TOKEN` with an app. A runner that still has one uses it only for a run that
arrives without a token. It also uses it for `tsune runner check`, which runs without the control
plane.

Before a person merges from the web app, Tsune asks GitHub whether the required review and checks
are there. It leaves out an approval by whoever [started the job](people.md#who-started-the-job).
For a rule of another kind, Tsune has only GitHub's merge state. GitHub does not document whether
that state counts a rule that the app can bypass, so keep the app off every bypass list.

## Limits

- **A token lasts one hour.** A local runner asks the control plane for a new token before each
  step, for the same repository. A late step, such as `merge`, starts with a full hour, so a whole
  run can take longer than an hour, but no step can.
- **Step timeouts must fit in the hour.** A step runs for its own `timeout`. Without one, it runs for
  the rest of the run: the pipeline's `timeout`, else `run_timeout`. Startup stops and names the step
  and the setting when a step could outlast its token. To let a run go past an hour, give every step
  a `timeout` of one hour or less.
- **Kubernetes runs keep the token that they started with.** There, the whole run must fit in an
  hour. A Kubernetes runner fails a run whose timeout is longer, before it starts a pod.
- **The key is the one long-lived secret.** Anyone who has it can make tokens for every repository
  that the app is installed on. Keep it readable only by the control plane's user. If it leaks,
  generate a new key in the app's settings, and delete the old one.
- **A key command moves the secret.** With `private_key_command`, the long-lived secret on the host
  is the login of the password manager. Another process of the same user can run the same command.
  On macOS, it can also read the environment of the command while it runs. Run the control plane
  as a user of its own, as on a [VM](vm-deployment.md).
