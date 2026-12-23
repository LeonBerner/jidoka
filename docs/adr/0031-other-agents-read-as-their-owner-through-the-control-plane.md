# 0031: Other agents read as their owner, through the control plane

*   **Status:** Accepted
*   **Date:** 2026-12-23
*   **Issue:** [#655](https://github.com/LeonBerner/jidoka/issues/655)

## Context

A host that runs Jidoka often runs other coding agents too, such as Claude Code sessions in a
terminal. Those agents need to read repositories on the forge. Jidoka has an account there, a GitHub
App or a Forgejo bot, but no way to share it.

That account reads every repository that Jidoka works on. Whoever gets a part of its access can
therefore read a repository that they may not read on the forge. An agent acts for a person, and
that person can have less access than Jidoka.

## Options

| | A token with an owner, checked on the forge (chosen) | A token with a list of repositories | A command that reads Jidoka's own key |
| --- | --- | --- | --- |
| Who decides what it reads | The forge, for the owner, within a list | Whoever made the list | Nobody |
| The owner loses access on the forge | It stops within minutes. A GitHub token that is already out lasts an hour at most | It goes on | It goes on |
| An admin takes the token over | Not possible | Possible | Possible |
| While the control plane is stopped | Only cached GitHub tokens work | Only cached GitHub tokens work | Works |

Forgejo has no token that only reads one repository for a short time, as a GitHub App has:

| | The control plane passes reads on (chosen) | Forgejo checks tokens that Jidoka signs | Jidoka makes a Forgejo token for each request |
| --- | --- | --- | --- |
| Forgejo version | 11, the oldest that Jidoka supports | 16 | 15 |
| What it needs | Nothing | An HTTPS address of the control plane that Forgejo can reach, and a setup by hand for each repository | The password of the bot |
| When access ends | At the next read | When the token expires | When Jidoka deletes the token |

## Decision

- **Every forge access token has an owner.** `jidoka token create <name> --forge-read <repository>
  --for <login>` makes one. Its role is `forge`, and it can do nothing else. No other token can do
  what it does, not even a full operator token.
- **The forge decides each time.** The token must name the repository, and the repository must be a
  project. Then the forge must say that the owner may read it. No answer means no.
- **Admins are not an exception.** Elsewhere, Jidoka does not ask the forge about its own admins
  ([ADR 0027](0027-the-forge-decides-who-may-read-a-repositorys-jobs.md)). Here it does, because the
  code leaves Jidoka.
- **The owner must read all of it.** On Forgejo, a team can give somebody the issues without the
  code. `Reads` counts that person as a reader, which is right for a list of jobs. `ReadsAll` does
  not.
- **Nobody can regenerate the token.** The new secret would act as the owner for whoever asked.
- **GitHub gives a token, and Forgejo is read through Jidoka.** For GitHub, the agent gets a token
  with `forge.ScopeRead` that lasts an hour. For Forgejo, the control plane passes on a git fetch and
  a fixed list of API reads at `/forge/`. The token of the bot never leaves it.
- **Read only.** Write access goes around the push guard and the merge gate, so it needs a decision
  of its own.
- **Git keeps the GitHub tokens.** `git credential-cache` holds them in memory until they expire.
- **The commands never read `config.yaml`.** Git runs a credential helper in the folder of the
  repository. A repository could hold a file that names another control plane, and the Jidoka token
  would go there.

## Consequences

- An owner must be on the team, with a linked account on each forge. An agent that belongs to nobody
  needs an account of its own.
- The git traffic of these agents on Forgejo goes through the control plane.
- Forgejo shows its bot more than it shows a reader. The list of API reads must leave out what only a
  writer sees, and what names other repositories.
- The limits hold only for an agent with an OS user of its own. An agent that runs as the user of the
  control plane can open the database, or change `private_key_command` and reload.
