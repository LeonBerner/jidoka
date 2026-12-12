# Documentation

Start with the [quick start](../README.md#quick-start).

## Use Jidoka

| Guide | Use it to |
| --- | --- |
| [Run API](run-api.md) | Start and follow jobs from any system |
| [MCP](mcp.md) | Let a bot run and watch jobs over Model Context Protocol |
| [GitHub Issues](github-issues.md) | Start a job by labeling a GitHub issue |
| [Linear](linear.md) | Start a job by assigning a Linear issue to Jidoka |
| [Factory files](factory.md) | Write pipelines and agents, and configure gates, triggers, retries, the merge gate, formal checks, PR Steward, and automations |
| [Pipeline recipes](pipelines.md) | Copy pipelines for cross-model review, approval gates, deploys, inputs, and observe mode |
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
| [Cloud Run deployment](cloud-run.md) | Run the control plane on Google Cloud Run with PostgreSQL and Secret Manager, as one service or one service for each role |
| [GKE releases](local-factory/continuous-deployment.md) | Release new images to a GKE cluster with a backup first |
| [Service level objectives](slo.md) | See how fast the control plane claims runs and delivers events at scale, and run the load harness |
| [Architecture](../ARCHITECTURE.md) | See how the pieces fit |
| [Security](../SECURITY.md) | Understand what a step can do |

## Build it

| Guide | Use it to |
| --- | --- |
| [Development](development.md) | Build, test, and contribute |
| [Vision](../VISION.md) | See what Jidoka is for, where it is, and what comes next |
| [Architecture decisions](adr/README.md) | Read why Jidoka is structured the way it is |
| [Runner protocol](runner-protocol.md) | Write a runner with the Go runner SDK, check it with the conformance suite, or debug how a runner talks to the control plane |
| [Design system](design-system.md) | Build web app screens with the tokens, the components, and the mark |
| [Glossary](../GLOSSARY.md) | Look up the words Jidoka uses |
| [Examples](../examples/README.md) | See the files that `jidoka init` installs |

## Design history

These specs were written before the code. The code and the
[architecture decisions](adr/README.md) are the record of what Jidoka does now.

| Spec | What it proposed |
| --- | --- |
| [One workflow, any trigger](designs/generic-runner.md) | One API, pipelines of steps, and runners |
| [Identity and access control](designs/identity-and-access.md) | GitHub OAuth, invites in the database, three roles, and public hardening |
| [PostgreSQL storage](designs/postgresql-storage.md) | A PostgreSQL backend, claims without locks, migrations, and leader leases |
| [Cloud Run packaging](designs/cloud-run-packaging.md) | The Cloud Run runtime, a container image with the config baked in, and Secret Manager |
| [Production Cloud Run and auth](designs/production-cloud-run.md) | The parent architecture for Cloud Run, PostgreSQL, baked config, and public auth |
| [Job sources](designs/issue-sources.md) | Where jobs come from, and how a new tracker plugs in |
| [Gates, inputs, and triggers](designs/gates-and-triggers.md) | Human approval gates, pipeline inputs, and linked job triggers |
| [GitHub-first design](designs/jidoka-redesign.md) | The first design, which One workflow, any trigger replaced |
