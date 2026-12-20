# internal/config

Loads and checks `config.yaml` for the control plane and `runner.yaml` for runners.

## Owns

- `internal/config`: `LoadConfig`, `LoadRunner`, `DecodeStrict`, the defaults, and the names of
  the environment variables that hold secrets.
  [docs/configuration.md](../../docs/configuration.md) documents the keys.

## Invariants

- A key the types do not define is an error that names it. An old key fails at startup instead
  of being ignored (`TestLoadConfigNamesOldKeys`, `TestLoadRunnerNamesOldKeys`). There are no
  aliases for renamed keys ([ADR 0002](../../docs/adr/0002-no-backward-compatibility.md)).
- Secrets come from the environment or from secret files, never from the YAML. Their fields are
  `yaml:"-"`, so a secret in the file is an unknown key (`TestForgesNeverReadATokenFromTheFile`).
- `credentials` names each secret a runner keeps from its steps, with the hosts
  that can receive it. A name cannot be in `env` too, which would give steps the value. A
  Kubernetes runner reads keys of its Secret, never a `file`. `LoadRunner` reads no value. The
  runner reads it when it starts (`TestACredentialsValueComesFromItsVariableOrItsFile`).
- `LoadRunner` refuses `JIDOKA_PROXY_SECRET` in `env`, which every step gets, or `docker.env`
  (`TestLoadRunnerRejectsInvalidConfiguration`).
- `CheckHomes` is the one check of home repositories: each is a project, and has none itself.
  `LoadConfig` runs it on the repositories the file lists
  (`TestProjectsRejectAHomeRepositoryThatCannotBeOne`). The control plane runs it on those and the
  ones added in the web app together.
- Relative paths resolve from the config file's directory, not the working directory.
- `server.trusted_proxies` refuses a public range wider than a /16 of IPv4 or a /32 of IPv6,
  which would let everyone in it name any address (`TestTrustedProxiesRefuseAWidePublicRange`). It
  reads an IPv4 range written as IPv6, or by NAT64 in `64:ff9b::/96` or `64:ff9b:1::/48`, as IPv4
  (`TestTrustedProxiesReadAnIPv4RangeWrittenAsIPv6AsIPv4`,
  `TestTrustedProxiesReadANAT64RangeAsTheIPv4RangeItCarries`). An empty list believes no one's
  `X-Forwarded-For`.
- `auth.proxy.header` cannot name a header Jidoka reads for something else, and needs
  `auth.proxy.match`, which has no default. Config refuses `github-id` with a header that the
  common proxies put a login in (`loginHeaders`), because a person can rename a login to another
  member's user ID. A value of the header must take the form the match says, in ASCII only
  (`ProxyMatch.Parse`). Its secret, `JIDOKA_PROXY_SECRET`, comes only from the environment.
  `ProxySignIn.Check` refuses a short secret or an empty `server.trusted_proxies` when the control
  plane starts, not when the CLI loads the file (`TestProxySignInIsSetFromTheFileOrTheEnvironment`).
- `login.copy` needs `sandbox.enabled`. Only a sandboxed login run has a private home to copy
  into, so the setting is an error elsewhere instead of one with no effect
  (`TestLoadRunnerRejectsLoginCopyWithoutTheSandbox`).
- `step_users` needs a local runner on Linux without `login`, because a step that runs as another
  user cannot use this user's logins (`TestLoadRunnerRejectsStepUsersItCannotApply`).
  `NewLocal`, not the config, checks that each slot gets a user of its own. It changes neither
  the runner's kind nor its isolation.
- A Kubernetes runner needs `warm_workspaces` and `kubernetes.warm_repository` together, so neither
  is ever a setting with no effect (`TestLoadRunnerRejectsInvalidConfiguration`).
- A runner's isolation follows from how `runner.yaml` runs steps (`Runner.Isolation`), never
  from a key of its own, so a runner cannot claim more than it gives
  (`TestARunnersIsolationFollowsFromWhereItRunsSteps`).
- `examples/config.yaml` must load (`TestExampleConfigurationLoads`). Change it with the types.

## Tests

- `go test ./internal/config` (unit)
