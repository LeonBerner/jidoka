# 0038: Jidoka is first a tool for one person, in the terminal

*   **Status:** Accepted. Amends [0020](0020-skills-one-router-and-formal-checks.md): one pipeline
    is built in, `formal-verify` becomes a recipe, and `jidoka init` and `jidoka factory upgrade`
    copy no files. Adds to [0037](0037-no-mcp-server.md)
*   **Date:** 2026-12-26
*   **Epic:** [#844](https://github.com/LeonBerner/jidoka/issues/844)

## Context

Jidoka was built as a tool for a team. It has a control plane, runners that a person starts apart
from it, a web app, members and roles. It has no users, and nobody needs the team parts today. One
person wants to start it on one machine, work in the terminal, and later use more machines.

The owner did research in December 2026. It looked at comparable tools, at systems with many
machines, at the security of agents, and at how a person extends a tool. The notes are with the
owner and not in this repository, so the findings here are a summary:

- **Hosted parts ended.** Of the tools that we looked at, several ended their hosted part in 2026
  and kept the local part. We found no tool that runs a pipeline with gates on the machines of
  the person, ends in a pull request and needs no account.
- **A step on the same machine is the main threat.** The attacks that we found had three forms:
  - An agent approved its own action through a settings file.
  - A web page called a local service that did not check the origin of the request.
  - A step took secrets from its environment.

  What a step can reach matters more than the type of the credential.
- **One coordinator is common.** Each job runner that we looked at has one coordinator and no
  election. Tools with a server on each machine still give shared work to one of them.
- **A thin interface can be replaced.** One tool replaced its whole terminal interface, and the
  new one used the same server.
- **Commands cost an agent less than a tool server.** [ADR 0037](0037-no-mcp-server.md) has the
  decision that followed.
- **A copy of the defaults goes stale.** A tool that copies its defaults into the folder of a
  person cannot update them. A tool that lays the files of the person over its defaults needs
  commands that show the result.
- **A file from a repository must not say what runs.** Each incident with hooks that we found
  had this cause. The decision about layers follows it.

## Decision

The first version builds what this record decides. Most of it does not exist yet.

- **One person first.** The first version is for one person on one machine. One command starts
  it, and it needs no settings file. The parts for a team stay, and this decision removes none.
- **The terminal first.** A terminal interface is the main interface, and its first screen is the
  inbox. Each action on a job is also a command that can print JSON. The web app stays.
- **Jidoka owns its engine.** It needs no special terminal. It reports its state with a status
  protocol that a terminal can read, and it depends on no code of a terminal.
- **Parts to build with.** Jidoka gives steps, agents, gates, triggers, events and an API. What is
  built in uses only those parts. A new workflow is a pipeline or a recipe, and the engine gets
  only the general part that the workflow needs.
- **Safe by default.** The sandbox is on. A step cannot reach the controls of the server, read
  the credential of the person or write a file that the server trusts. Each request needs a
  credential, on loopback too. A person can change a default.
- **Layers.** The defaults live in the program, with one built-in pipeline. The folder of the
  person holds only their changes, and only that folder can replace a built-in file.
- **No hosted service.** Jidoka has no server of ours, no account, no relay and no telemetry.
- **More machines later.** Runners on other machines work today. Later each machine runs the same
  server, and one server has the main role for work that needs one owner. The first version keeps
  this possible with five rules:
  1. The server stays two parts in one program: one decides, and one runs steps. They talk
     through the runner protocol.
  2. Every interface uses the API and takes the address of a server.
  3. A job records which machine ran it, and can ask for one.
  4. Each client holds a named credential that a person can remove.
  5. A step can never reach the controls of the server.
- **A small promise, later.** A later record will supersede
  [ADR 0002](0002-no-backward-compatibility.md) and name the surface that stays stable. The
  candidates are the commands with `--json`, their exit codes and a revision of the API.

## Consequences

- `VISION.md` describes a tool for one person, and says which parts are a plan.
- The sandbox, the egress proxy and the checks of each request become part of the first start.
  Some tools need an exception in the sandbox on macOS.
- `jidoka init` stops copying files, and the command that upgrades the copies goes.
- A feature with one fixed workflow needs a reason. The first question is whether a pipeline can
  do it.
- The rebuild of the web app waits until the terminal interface had two weeks of use.
- Until the rename ([#915](https://github.com/LeonBerner/jidoka/issues/915)), the docs say
  "runner" where this record says "server" for a machine that runs steps.
- [ADR 0002](0002-no-backward-compatibility.md) still holds until that later record.
