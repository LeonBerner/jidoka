# Documentation

Each page covers one topic. It says what the thing is, then how to set it up, then the reference,
then how it works. To run a first job, start with the [quick start](quick-start.md).

## Install and run Tsune

| Page | Use it to |
| --- | --- |
| [Quick start](quick-start.md) | Run a first job on your machine |
| [VM deployment](vm-deployment.md) | Run the control plane and a runner on a VM |
| [Docker](docker.md) | Run the control plane and a runner in one container |
| [Runners](runners.md) | Add a local, Docker or Kubernetes runner, and choose the jobs that it takes |
| [Sandbox and isolation](sandbox.md) | Limit what a step can read, write and reach |
| [Warm workspaces](warm-workspaces.md) | Start runs from a workspace that is already set up |
| [Credentials](credentials.md) | Choose the keys and tokens that steps get, and keep them out of steps |
| [Reach Tsune from another device](remote-access.md) | Open the web app through a VPN, a tunnel or a reverse proxy |
| [People and tokens](people.md) | Invite people, set their roles and make API tokens |
| [Configuration](configuration.md) | Look up every setting of `config.yaml` and `runner.yaml` |
| [Monitoring](monitoring.md) | Send job traces, scrape metrics, and export a job's events |
| [GKE releases](local-factory/continuous-deployment.md) | Release new images to a GKE cluster, with a backup first |
| [Move an old installation](move-from-jidoka.md) | Move an installation from before the new name, with its database and tokens |

## Connect a forge and a tracker

| Page | Use it to |
| --- | --- |
| [GitHub App](github-app.md) | Give each run a short-lived token for its own repository |
| [Repository access for other agents](other-agents.md) | Let a coding agent outside Tsune read what its owner may read on GitHub and Forgejo |
| [Forgejo](forgejo.md) | Work on repositories on a Forgejo server, such as Codeberg |
| [GitHub Issues](github-issues.md) | Start a job when someone labels a GitHub issue |
| [Linear](linear.md) | Start a job when someone hands a Linear issue to Tsune |
| [Issue trackers](trackers.md) | Choose a pipeline per issue, and see what every tracker does |
| [Home repositories](home-repository.md) | Share a factory across repositories, and turn one request into work in each of them |

## Build the factory

| Page | Use it to |
| --- | --- |
| [Factory](factory.md) | Check, reload and upgrade the factory, and find each of its topics |
| [Pipelines](pipelines.md) | Write pipelines: steps, inputs, retries and timeouts |
| [Gates](gates.md) | Pause a job until a person approves it |
| [Linked jobs](linked-jobs.md) | Start a job from another job, after a merge or in several repositories |
| [Step reference](step-reference.md) | Look up the commands, variables and files that a step can use |
| [Pipeline recipes](recipes.md) | Copy a pipeline for a review by a second model, deploys, inputs or observe mode |
| [Agents and skills](agents-and-skills.md) | Write agents, give them skills, and choose a harness, a model and an effort |
| [Automations](automations.md) | Start jobs on a cron schedule |
| [Merging](merging.md) | Choose a merge policy, and see what a change needs before it merges |
| [Push guard](push-guard.md) | Choose which changes Tsune holds before a push, and allow a held push |
| [Checks](checks.md) | Declare the checks that every change must pass, and add formal checks |
| [PR Steward](pr-steward.md) | Let Tsune fix failed checks, conflicts and review comments on its pull requests |
| [Lessons](lessons.md) | Turn people's corrections into changes to the factory |
| [Budgets and prices](budgets.md) | Limit what a job or a day can spend |
| [Find the job behind a line](blame.md) | See which job a line of code came from, and why the job ran |
| [Evals](evals.md) | Run past jobs again with a changed factory, and compare the results |

## Drive Tsune from another system

| Page | Use it to |
| --- | --- |
| [Run API](run-api.md) | Start, follow and decide jobs from any system |
| [Runner protocol](runner-protocol.md) | Write a runner, or check one with the conformance suite |

## Understand Tsune

| Page | Use it to |
| --- | --- |
| [Architecture](../ARCHITECTURE.md) | See the parts of Tsune and the life of a job |
| [Security](../SECURITY.md) | See what a step can do, and what Tsune protects |
| [Access](access.md) | See who can read and write what through Tsune |
| [Runner security](runner-security.md) | See what a step can reach on each kind of runner |
| [Vision](../VISION.md) | See what Tsune is for, where it goes and what is built |
| [Glossary](../GLOSSARY.md) | Look up the words that Tsune uses |
| [Service level objectives](slo.md) | See how fast the control plane works at scale, and run the load harness |

## Work on Tsune

| Page | Use it to |
| --- | --- |
| [Set up and contribute](dev/setup.md) | Build, test and generate, and open a pull request |
| [Change paths](dev/change-paths.md) | Find each file to touch for a job field, a setting, a harness, a merge rule or the API |
| [Jobs and runs](dev/jobs-and-runs.md) | Keep the lock order, the leases, the outbox and the workflow correct |
| [Security in the code](dev/security.md) | Keep the rules on access, credentials and what Tsune does not trust |
| [Web app](dev/web.md) | Change the web app, and check its screens |
| [Releasing](releasing.md) | Title commits, release a version, and replace the signing key |
| [Writing](writing.md) | Write docs, comments and pull requests in short, plain sentences |
| [Design system](design-system.md) | Build web app screens with the tokens, the components and the mark |
| [Public site](public-site.md) | Change and publish the public site, and keep its look |
| [Architecture decisions](adr/README.md) | Read why Tsune is built the way it is |
| [Examples](../examples/README.md) | See the files that `tsune init` installs |
