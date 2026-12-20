# Documentation

Start with the [quick start](../README.md#quick-start).

## Use Jidoka

| Guide | Use it to |
| --- | --- |
| [Run API](run-api.md) | Start and follow jobs from any system |
| [MCP](mcp.md) | Let a bot run and watch jobs over Model Context Protocol |
| [GitHub Issues](github-issues.md) | Start a job by labeling a GitHub issue |
| [Linear](linear.md) | Start a job by assigning a Linear issue to Jidoka |
| [Issue trackers](trackers.md) | Choose a pipeline per issue, and see how replies and polling work in every tracker |
| [Factory files](factory.md) | Write pipelines and agents, and configure gates, triggers, retries, the merge gate, formal checks, PR Steward, and automations |
| [Pipeline recipes](pipelines.md) | Copy pipelines for cross-model review, approval gates, deploys, inputs, and observe mode |
| [Home repositories](home-repository.md) | Share instructions, skills and docs across repositories, and turn one request into a pull request in each repository it touches |
| [Merge policies](merge-policies.md) | Configure risk-based auto-merge and starter policies |
| [Evals](configuration.md#trying-a-factory-change-on-past-jobs) | Replay past jobs with a changed prompt, model, or pipeline, and compare the results |

## Run it

| Guide | Use it to |
| --- | --- |
| [Configuration](configuration.md) | Look up every setting, including live reload, webhooks, and PR Steward |
| [Runners](runners.md) | Add local runners (with the sandbox on macOS and Linux), Docker runners (with optional gVisor), and Kubernetes runners |
| [Credentials](credentials.md) | Choose the credentials that steps get |
| [GitHub App](github-app.md) | Give each run a short-lived token for its own repository |
| [Forgejo](forgejo.md) | Work on repositories on a Forgejo server, such as Codeberg, and start jobs from its issues |
| [Job traces](configuration.md#job-traces) | Send each job to an OpenTelemetry collector as one trace |
| [Job events](configuration.md#exporting-a-jobs-events) | Export a job's event log as JSON lines, and rebuild the job tables from the log |
| [Reach Jidoka from another device](remote-access.md) | Open the web app from your phone or another computer through a VPN, tunnel or reverse proxy of your choice |
| [Docker](docker.md) | Run the control plane and a runner in one container, so agents never see your home folder or logins |
| [VM deployment](vm-deployment.md) | Run the control plane and a runner on a VM |
| [GKE releases](local-factory/continuous-deployment.md) | Release new images to a GKE cluster with a backup first |
| [Service level objectives](slo.md) | See how fast the control plane claims runs and delivers events at scale, and run the load harness |
| [Architecture](../ARCHITECTURE.md) | See how the pieces fit |
| [Security](../SECURITY.md) | Understand what a step can do |

## Build it

| Guide | Use it to |
| --- | --- |
| [Development](development.md) | Build and test Jidoka, and open a pull request |
| [Releasing](releasing.md) | Title commits, cut a release, and replace the signing key |
| [Vision](../VISION.md) | See what Jidoka is for, where it is, and what comes next |
| [Architecture decisions](adr/README.md) | Read why Jidoka is structured the way it is |
| [Runner protocol](runner-protocol.md) | Write a runner with the Go runner SDK, check it with the conformance suite, or debug how a runner talks to the control plane |
| [Design system](design-system.md) | Build web app screens with the tokens, the components, and the mark |
| [Glossary](../GLOSSARY.md) | Look up the words Jidoka uses |
| [Writing](writing.md) | Write docs, comments and pull requests in short, plain sentences |
| [Examples](../examples/README.md) | See the files that `jidoka init` installs |
