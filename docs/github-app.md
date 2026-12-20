# GitHub App

With a GitHub App, no long-lived GitHub token sits on the control plane or the runners.
The control plane holds the app's private key. For each run it makes a new token that
reaches the job's repository and nothing else, and that GitHub stops accepting after one
hour. A run whose project has a [home repository](configuration.md#home-repositories) gets a
second token, which only reads that repository's code. A run in a home repository gets one more
token for each owner of the [projects it can read](factory.md#the-projects-of-a-home-repository).
Each of those tokens only reads the code of those projects. The runner hands the token for the
job's repository to the steps in place of its own `GH_TOKEN`.

A run's agents get one more token for the job's repository. It reads what the run's token can
change, and it changes nothing. So GitHub refuses an agent's push, comment or merge, however the
agent makes one. Only Jidoka's own commands in `run:` steps, such as `jidoka push` and
`jidoka pr open`, hold the token that writes
([Which token an agent gets](credentials.md#which-token-an-agent-gets)).

A prompt injection in one repository can then write only to that repository, and only for the
rest of that run. An agent that it steers cannot write at all, short of reading the token that
writes from the script that started it.

## What a run's token can do

Jidoka asks GitHub for exactly these permissions on the token for the job's repository
(`internal/githubapp/app.go`). On the token for a home repository, and on the tokens for a home
repository's projects, it asks for Contents: Read alone. The app must have all of them, or
GitHub refuses the token and the job fails.

| Permission | Access | Used for |
| --- | --- | --- |
| Contents | Read and write | Clone and push the job's branch |
| Pull requests | Read and write | Open and update the pull request, and track it after the run |
| Issues | Read and write | Read issues, post comments and set an issue's status |
| Checks | Read | Read CI results on the pull request, and a failed check's annotations |
| Commit statuses | Read | Read CI results that use statuses |
| Actions | Read | Read workflow run status for `gh pr checks`, and a failed job's log |
| Metadata | Read | Always granted by GitHub |

The token that a run's agents get has each of the first six at Read and nothing more. The app
needs no other permission for it.

Neither token can change workflow files, settings, secrets, branch protection, or any other
repository. GitHub refuses a push that changes `.github/workflows/`, because the app has no
Workflows permission.

The control plane's own GitHub calls, such as a search for a job's pull request or a comment,
use tokens from the same app with the same permissions. The control plane reuses each token
until ten minutes before it expires.

### Running a check again

To let [PR Steward](factory.md#why-a-check-failed) run a flaky or cancelled GitHub Actions job
again, give the app **Actions: Read and write**. That permission also lets a token cancel runs
and start workflows, so no run's token ever has it. Only the control plane asks for it. It asks
in a token of its own for each rerun, with nothing else in it. An app without it works as
before: GitHub refuses that token, and the pull request stays open for a person with the
reason.

## Set it up

This takes about ten minutes. Sign in to GitHub as the account that owns the
repositories, or as an owner of their organization.

### 1. Create the app

Open this link. It fills in the form with no webhook, the permissions above and private
installation:

```text
https://github.com/settings/apps/new?name=jidoka-yourname&url=https://github.com/LeonBerner/jidoka&webhook_active=false&public=false&contents=write&pull_requests=write&issues=write&checks=read&statuses=read&actions=read
```

Change `jidoka-yourname` to a name of your own. App names are unique across GitHub, and
pull requests and comments show it as `jidoka-yourname[bot]`. For an organization, start
from **Settings > Developer settings > GitHub Apps > New GitHub App** in the organization.
Then fill in the same values by hand.

Before you create it, check the form, because GitHub does not always apply every value
from the link:

- **Webhook**: **Active** is cleared. Jidoka does not use app webhooks, so nothing has
  to reach your host from the internet.
- **Repository permissions**: exactly the six in the table above. Every other permission,
  and every organization and account permission, is **No access**.
- **Where can this GitHub App be installed?**: **Only on this account**.

Select **Create GitHub App**. Note the **App ID** at the top of the next page.

### 2. Make a private key

On the app's page, under **Private keys**, select **Generate a private key**. Your browser
downloads a `.pem` file. Put it next to `config.yaml`, inside `.jidoka/`, which git
ignores. Make it readable only by the user that runs the control plane:

```sh
mv ~/Downloads/jidoka-yourname.*.private-key.pem .jidoka/github-app.pem
chmod 600 .jidoka/github-app.pem
```

For a [VM](vm-deployment.md), copy it over, hand it to the `jidoka` user, then delete
the downloaded copy:

```sh
scp ~/Downloads/jidoka-yourname.*.private-key.pem VM_HOST:/home/jidoka/.jidoka/github-app.pem
ssh VM_HOST 'chown jidoka:jidoka /home/jidoka/.jidoka/github-app.pem && chmod 600 /home/jidoka/.jidoka/github-app.pem'
rm ~/Downloads/jidoka-yourname.*.private-key.pem
```

### 3. Install it on your repositories

Do not choose **All repositories** in this step. Anyone with the key can make tokens for
every repository that the app is installed on.

1. Select **Install App** in the app's sidebar, then **Install** next to your account.
2. Choose **Only select repositories**, and pick the repositories that Jidoka works on.
3. Select **Install**.

### 4. Tell Jidoka

Add the app to `config.yaml`:

```yaml
github:
  handle: jidoka-bot
  repositories: [owner/name]
  app:
    id: 123456
    private_key_file: .jidoka/github-app.pem
```

Every repository in `repositories` must be one that the app is installed on, home repositories
included.

Restart the control plane. It reads the key at startup and stops with an error if it
cannot use it. On a VM:

```sh
systemctl restart jidoka-control-plane jidoka-runner
```

Runs commit as the app's bot account, such as `jidoka-yourname[bot]`. So GitHub shows the
app as the author of every commit, pull request, comment and merge. Jidoka looks up the
account from the app the first time a run starts.

Runners no longer need `GH_TOKEN`. A runner that still has one uses it only for a run that
arrives without a token, and for `jidoka runner check`, which runs without the control
plane.

### 5. Check it works

Open **Settings** in the web app. **Integrations → GitHub** shows the app's bot account. It
also warns about default branches with no protection. **Projects** flags any project that the
app is not installed on. Add more projects there, with no restart. Each one needs the app
installed on it first.

Then start a job on one of the repositories, from the web app's **New job** form or the
[run API](run-api.md). If the checkout step succeeds, the app works. If the job fails before
any step runs, its page says why:

| Message | Fix |
| --- | --- |
| `the GitHub App is not installed on owner/name` | Install the app on that repository, as in step 3 |
| `GitHub replied 422: The permissions requested are not granted to this installation` | The app or its installation is missing a permission. See below |

## Keep the app off every bypass list

Never add Jidoka's app to the **Bypass list** of a ruleset. Never add it to the people and apps
that a branch protection rule lets past its requirements. Jidoka merges with the app's token. An
app that can bypass a rule could merge a pull request without the review or check that the rule
asks for, whoever asked for the merge.

Check each repository under **Settings > Rules > Rulesets** and **Settings > Branches**, and the
organization's rulesets too. Before a person merges from the web app, Jidoka also asks GitHub
itself whether the required review and checks are there. It leaves out an approval by whoever
[started the job](factory.md#who-started-the-job). But for a rule of another kind, Jidoka has
only GitHub's merge state. GitHub does not document whether that state counts a rule that the
app can bypass.

## Change the app's permissions

A change to a permission on the app does not change existing installations. GitHub asks the
account that installed the app to accept the change first. Until then, tokens keep the old
permissions, and Jidoka's request fails with the `422` above.

1.  Open the app's settings, then **Permissions & events**. Set the permissions in the
    table above and select **Save changes**.
2.  Open [Installed GitHub Apps](https://github.com/settings/installations), or the
    organization's **Settings > GitHub Apps**, and select **Configure** next to the app.
3.  Accept the new permissions in the banner at the top of the page.

## Limits

- A token lasts one hour. A local runner asks the control plane for a new one before each
  step, for the same repository. So a late step such as `merge` starts with a full hour.
  No step can run longer than an hour, but a whole run can. A step runs for its own
  `timeout`. Without one, it runs for the rest of the run: the pipeline's `timeout`, else
  `run_timeout`. When a step could outlast its token, startup stops and names the step and the
  setting. To let a run go past an hour, give every step a `timeout` of one hour or less.
- Kubernetes runs keep the token they started with, so there the whole run must fit in an
  hour. A Kubernetes runner fails a run whose timeout is longer, before it starts a pod.
- The key is the one long-lived secret left. Anyone who has it can make tokens for every
  repository the app is installed on. Keep it readable only by the control plane's user.
  If it leaks, generate a new one in the app's settings and delete the old one.
