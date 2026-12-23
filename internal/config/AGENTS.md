# internal/config

The config module loads and checks `config.yaml` for the control plane and `runner.yaml` for
runners.

## Owns

- `internal/config`: `LoadConfig`, `LoadRunner`, `DecodeStrict`, the defaults, and the names of
  the environment variables that hold secrets.
  [docs/configuration.md](../../docs/configuration.md) documents the keys.

## Invariants

### Keys and paths

- **Unknown keys fail.** A key that the types do not define is an error that names it. So an old
  key fails at startup, and Jidoka never ignores it. There are no aliases for renamed keys
  ([ADR 0002](../../docs/adr/0002-no-backward-compatibility.md)). Held by `TestLoadConfigNamesOldKeys` and
  `TestLoadRunnerNamesOldKeys`.
- **Relative paths.** A relative path resolves from the config file's directory, not the working
  directory.
- **Timeouts.** `ParseTimeout` is the one check of a timeout in `config.yaml` and in a pipeline. It
  refuses less than `1s`, because a run request carries whole milliseconds, where 0 has another
  meaning. Held by `TestLoadConfigRejectsInvalidValues` and, in `internal/factory`, by
  `TestATimeoutUnderOneSecondIsRefused`.
- **The example loads.** `examples/config.yaml` must load, so change it with the types. Held by
  `TestExampleConfigurationLoads`.

### Secrets

- **Not in the YAML.** Secrets come from the environment, from secret files or from
  `github.app.private_key_command`, never from the YAML. Their fields are `yaml:"-"`, so a secret
  in the file is an unknown key. Held by `TestForgesNeverReadATokenFromTheFile`.
- **`credentials`.** `credentials` names each secret that a runner keeps from its steps, with the
  hosts that can receive it. A name cannot be in `env` too, because `env` would give steps the
  value. A Kubernetes runner reads keys of its Secret, never a `file`. `LoadRunner` reads no
  value, and the runner reads it when it starts. Held by
  `TestACredentialsValueComesFromItsVariableOrItsFile`.
- **The proxy secret stays out of steps.** `LoadRunner` refuses `JIDOKA_PROXY_SECRET` in `env`,
  which every step gets, and in `docker.env`. Held by `TestLoadRunnerRejectsInvalidConfiguration`.

### Home repositories

- **One check.** `CheckHomes` is the one check of home repositories. Each home must be a project,
  and must have no home itself. `LoadConfig` runs it on the repositories that the file lists. The
  control plane runs it on those and the ones added in the web app together. Held by
  `TestProjectsRejectAHomeRepositoryThatCannotBeOne`.

### Proxies and sign-in

- **Trusted proxies stay narrow.** `server.trusted_proxies` refuses a public range wider than a
  /16 of IPv4 or a /32 of IPv6. A wider range would let everyone in it name any address. Held by
  `TestTrustedProxiesRefuseAWidePublicRange`.
- **IPv4 written as IPv6.** `server.trusted_proxies` reads an IPv4 range written as IPv6 as IPv4.
  It does the same for a NAT64 range in `64:ff9b::/96` or `64:ff9b:1::/48`. Held by
  `TestTrustedProxiesReadAnIPv4RangeWrittenAsIPv6AsIPv4` and
  `TestTrustedProxiesReadANAT64RangeAsTheIPv4RangeItCarries`.
- **An empty list trusts no one.** An empty `server.trusted_proxies` believes no one's
  `X-Forwarded-For`.
- **The proxy header.** `auth.proxy.header` cannot name a header that Jidoka reads for something
  else. It needs `auth.proxy.match`, which has no default. A value of the header must take the
  form that the match says, in ASCII only (`ProxyMatch.Parse`).
- **No logins as IDs.** Config refuses `github-id` with a header that the common proxies put a
  login in (`loginHeaders`). A person can rename a login to another member's user ID.
- **The proxy secret.** The proxy's secret, `JIDOKA_PROXY_SECRET`, comes only from the
  environment. `ProxySignIn.Check` refuses a short secret or an empty `server.trusted_proxies`.
  It does so when the control plane starts, not when the CLI loads the file. Held by
  `TestProxySignInIsSetFromTheFileOrTheEnvironment`.

### Runner settings

- **`login.copy` needs the sandbox.** `login.copy` needs `sandbox.enabled`, because only a
  sandboxed login run has a private home to copy into. Elsewhere the setting would have no
  effect, so it is an error. Held by `TestLoadRunnerRejectsLoginCopyWithoutTheSandbox`.
- **`step_users`.** `step_users` needs a local runner on Linux without `login`. A step that runs
  as another user cannot use this user's logins. `NewLocal`, not the config, checks that each slot
  gets a user of its own. The setting changes neither the runner's kind nor its isolation. Held by
  `TestLoadRunnerRejectsStepUsersItCannotApply`.
- **Kubernetes warm workspaces.** A Kubernetes runner needs `warm_workspaces` and
  `kubernetes.warm_repository` together, so neither is a setting with no effect. Held by
  `TestLoadRunnerRejectsInvalidConfiguration`.
- **Isolation is not a key.** A runner's isolation follows from how `runner.yaml` runs steps
  (`Runner.Isolation`), never from a key of its own. So a runner cannot claim more isolation than
  it gives. Held by `TestARunnersIsolationFollowsFromWhereItRunsSteps`.

## Tests

- `go test ./internal/config` (unit)
