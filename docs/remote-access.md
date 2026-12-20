# Reach Jidoka from another device

The control plane answers on one port, `7331`, and by default only to the machine that it runs on.
To decide a gate from your phone or to open a job from another computer, put something in front of
that port. It can be a private network such as a mesh VPN, a tunnel, or a reverse proxy. Jidoka has
no plugin for any of them and relies on none. Choose one, tell Jidoka how people reach it, and run
the checks below to confirm that the setup is safe.

## Tell Jidoka how it is reached

Set these in `config.yaml`, or in the environment. The environment is the easier place in a
container, because `/data/config.yaml` then needs no edit. While a variable is set, Jidoka
ignores the matching key in `config.yaml`. The control plane reads them when it starts, so
restart it after a change.

| Setting | Environment | Set it to |
| --- | --- | --- |
| `server.public_url` | `JIDOKA_PUBLIC_URL` | The address you open in the browser, such as `https://jidoka.example.net`. It must be `https://` unless it is loopback (`localhost`, `127.0.0.1` or `[::1]`), and the certificate in front must cover its name |
| `server.trusted_proxies` | `JIDOKA_TRUSTED_PROXIES` | The address the proxy in front connects to Jidoka from, or a list of them, but only an address that code you do not trust cannot connect from. See [Trust only your proxy](#trust-only-your-proxy). Leave it empty when nothing in front adds `X-Forwarded-For`, such as a VPN that only carries packets, or when the proxy has no address of its own |
| `server.listen` | `JIDOKA_LISTEN` | Where Jidoka listens. Leave the default unless the proxy cannot reach it there |
| `auth.github.enabled` | `JIDOKA_GITHUB_SIGNIN` | `true` to sign in with GitHub. Needs `GITHUB_OAUTH_CLIENT_ID` and `GITHUB_OAUTH_CLIENT_SECRET` from a GitHub OAuth app whose callback is `<public_url>/auth/github/callback`. Turns token sign-in off unless `auth.disable_token_signin` says otherwise |
| `auth.allow_token_only_public` | `JIDOKA_ALLOW_TOKEN_ONLY_PUBLIC` | `true` to sign in with only a token at an address other than loopback. Only when the address is on a private network that the internet cannot reach and only your devices may use |

The control plane refuses to start when:

- `public_url` is not loopback and not `https://`.
- `public_url` is not loopback, and neither GitHub sign-in nor `allow_token_only_public` is on.
- `listen` is not loopback and `public_url` is not set, unless `allow_token_only_public` is on.
  Without `public_url`, it cannot tell its own name from another, so it would answer to any.

Which sign-in fits depends on who can reach the address:

| What is in front | Who can reach the address | Sign in with |
| --- | --- | --- |
| A private network (mesh VPN) with an HTTPS proxy on it | Only the devices the network's access rules allow | A token (`allow_token_only_public`) or GitHub |
| A tunnel with a sign-in of its own in front | Anyone, after the tunnel's sign-in | GitHub |
| A reverse proxy on a server, or a tunnel without a sign-in | Anyone | GitHub |

A proxy that asks you to sign in first, such as a zero trust gateway, adds a layer. Jidoka still
asks who you are, because its roles decide what you may do. The exception is when the proxy tells
Jidoka who you are: see [Sign people in at the proxy](#sign-people-in-at-the-proxy). Runners, the
CLI and MCP clients cannot pass a sign-in page in a browser. So let them through with the
gateway's machine credentials, not by exempting a path.

## What the thing in front must do

Anything that does these five things works:

1. **Serve HTTPS with a certificate your devices trust, for the name in `public_url`.** A
   self-signed certificate makes every device warn, unless you install your own certificate
   authority on each device.
2. **Forward requests to Jidoka with the Host of `public_url` or of `localhost`.** Jidoka answers
   only to those names. So nobody can use a page whose URL names another host to reach it (DNS
   rebinding). A request under another name gets `421 Misdirected Request`. The exception is a
   control plane that listens on all addresses, as in the Docker image. It sends a browser on to
   `public_url`.
3. **Pass a response on while it is still open.** The job pages update through responses that stay
   open as long as the page does. A proxy that holds a response back until it ends leaves the pages
   stale. Each of these responses sends a message at least every 30 seconds. So a proxy that
   closes an idle response after a longer timeout leaves it open. When a proxy closes one anyway,
   the web app opens it again, and waits up to 30 seconds between tries.
4. **Append the address it saw to `X-Forwarded-For`.** The sign-in limit and the audit log count
   by the address of the person. Jidoka reads that address from the header, but only on a request
   from an address in `trusted_proxies`. It reads the header from the right, passes over each
   entry that is in `trusted_proxies`, and takes the first entry that is not. Any other request
   counts as the address that sent it, and the log names each of the first eight such senders
   once. A proxy that passes on the header it got without appending lets anyone name any address.
   So trust a proxy only after check 4.
5. **Be the only way in.** A request that reaches Jidoka's port without passing through the proxy
   skips the proxy's HTTPS. If it arrives from an address in `trusted_proxies`, it can also name
   any address in `X-Forwarded-For`. To listen on `127.0.0.1` is not always enough. Software in
   front that shares Jidoka's network can forward its own address's port to loopback. Then a peer
   arrives from `127.0.0.1` like the proxy does. Check 2 below tells you.

## Trust only your proxy

Jidoka believes an `X-Forwarded-For` entry only when an address in `trusted_proxies` wrote it.
Anything that connects to Jidoka from a trusted address can write any entry, so it can name any
address. It can then spend the sign-in attempts of a person's address and lock them out, or hide
behind another address in the audit log.

So list an address only if code that you do not trust cannot connect from it. Agent steps are such
code, and these are the ways that they share an address with a proxy:

- The steps of a runner with isolation `none` or `process` share its machine's network. On the
  proxy's machine, they connect from `127.0.0.1` like the proxy does.
- In the [Docker image](docker.md), the steps share the container's network. They connect from
  `127.0.0.1` and from the container's own address.
- Every process on a host reaches a port published on the host's `127.0.0.1` from the gateway of
  Docker's network, `172.17.0.1` on the default one. A container that can reach the host's loopback
  reaches the port from there too, as the Docker image's own steps do through `host.lima.internal`
  with Colima.

Instead, give the proxy an address of its own. Run it in a container with a fixed address on a
Docker network of its own. Keep that address out of the network's `--ip-range`, so Docker gives
it to no other container. Trust that address alone, as in [In a container](#in-a-container).
Or leave `trusted_proxies` empty. Every request then counts as the proxy's address, so everyone
shares one sign-in limit, and the audit log names the proxy.

Jidoka warns at start about an entry in `trusted_proxies` that holds an address of its own
machine or container, loopback included, and about any range wider than one address.

## Check your setup

Run these from another device on the same network or tunnel, such as your phone. They hold for
any VPN, tunnel or proxy, and each one fails when the matching point above does not hold.

1. **HTTPS.** Open `public_url`. The page loads with no certificate warning.
2. **The only way in.** For every address the machine or container has on that network, open
   `http://<address>:7331/healthz` with a short timeout, such as
   `curl -m 5 http://100.101.102.103:7331/healthz`. Each one fails to connect. An answer means
   people can reach Jidoka around the proxy.
3. **Who can reach it.** With token sign-in only, turn the private network off on the phone and
   open `public_url` over mobile data. It does not load. Then read the network's access rules:
   only your own devices may reach the address. Jidoka checks part of this itself. With token
   sign-in only, it looks up the name in `public_url` when it starts, and logs a warning when the
   name resolves to a public address. It asks the resolver of its own machine, and a private
   network can give that resolver a different answer than the internet gets. A start without the
   warning does not prove that the name is private.
4. **Addresses.** Sign in, then find the `auth.login.succeeded` line in the control plane's log.
   Its `peer` is the address that connected to Jidoka. With `trusted_proxies` empty, its `ip` is
   that address too, and everyone shares one sign-in limit. That setup is safe, and the check
   ends there. `peer` is not always the proxy's own address. Behind a port that Docker publishes,
   it is Docker's gateway, such as `172.17.0.1`. Every process on the host connects from that
   gateway, so you must never trust it. To count each person by their own address instead, do
   three things. Put the proxy on a network of its own, as in [In a container](#in-a-container).
   Add its address to `trusted_proxies`, and restart Jidoka. Jidoka warns at start when a trusted address is one of
   its own or its gateway. Then, from the
   device, send through the proxy a request that names an address you do not use. With GitHub
   sign-in:

   ```sh
   curl -H 'X-Forwarded-For: 192.0.2.1' https://jidoka.example.net/auth/github/callback
   ```

   With token sign-in:

   ```sh
   curl -H 'X-Forwarded-For: 192.0.2.1' -H 'Content-Type: application/json' -d '{"token":"wrong"}' \
     https://jidoka.example.net/api/jidoka.v1.IdentityService/SignIn
   ```

   Find the `auth.login.denied` line it leaves. Its `ip` must be your device's address:
   - If `ip` is `192.0.2.1`, Jidoka believed the address you named, so anyone can name any
     address. Either the proxy passes on the header it got, or `trusted_proxies` holds your
     device's address. Make the proxy append the address it saw, as nginx does with
     `proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;`, and keep only proxies'
     addresses in `trusted_proxies`.
   - If `ip` is still the proxy's address, the proxy adds no header, so trusting it changes
     nothing. Make it append the address it saw, or remove its address from `trusted_proxies`.
5. **Live pages.** Open a running job and leave the page alone for five minutes. Its log keeps
   growing without a reload.

## Sign people in at the proxy

Some proxies sign a person in before they reach Jidoka, and pass on who that person is in a
request header, such as `X-Forwarded-Email`. Jidoka can sign them in as the member that header
names, so that nobody types a token. Set these, then restart:

| Setting | Environment | Set it to |
| --- | --- | --- |
| `auth.proxy.header` | `JIDOKA_PROXY_HEADER` | The header in which the proxy names the person |
| `auth.proxy.match` | `JIDOKA_PROXY_MATCH` | `email` when the header holds the person's email, which is what common proxies send. `github-id` only when you know the header holds their GitHub user ID. There is no default |
| None, it is a secret | `JIDOKA_PROXY_SECRET` | At least 32 random characters, such as the output of `openssl rand -hex 32` |

The control plane refuses to start without the match and the secret. The secret proves the
proxy. If `server.trusted_proxies` lists any address, the header must also come from one of
them. Leave it empty when the proxy runs on Jidoka's own machine. When the proxy runs on another
machine, list its address, so that a secret that leaks is not enough on its own. Jidoka warns at
start when the list is empty and it listens beyond loopback. If you trust loopback there, every
local process, agent steps included, can name any address in `X-Forwarded-For`. The secret does
not prevent that. Then set up the proxy:

1. Set the header to the person the proxy signed in, in place of any copy the browser sent, on
   every request. That includes the paths the proxy lets through without signing anyone in, such
   as paths you open for runners and the CLI. A proxy that adds a second copy makes Jidoka sign in
   nobody. A proxy that passes on the browser's copy lets anyone sign in as any member.

   Use `github-id` only with a header that holds the GitHub user ID. Never use it with a header
   that holds a login, even a login that is a number. A person can rename their GitHub login to
   another member's user ID, and would then sign in as that member. For example, oauth2-proxy
   with GitHub puts the login in `X-Forwarded-User` and the email in `X-Forwarded-Email`. So use
   `X-Forwarded-Email` with `match: email`. Jidoka refuses to start with `github-id` and
   `X-Forwarded-User`, `X-Auth-Request-User`, `Remote-User` or `X-Forwarded-Preferred-Username`.
   It checks only the header's name. So a proxy that puts a login under any other name gets past
   the check. Choose `github-id` only when you know what the header holds.
2. Add `Jidoka-Proxy-Secret: <the secret>` to every request it passes to Jidoka.
3. Give the secret to the proxy and the control plane only, never to a runner or a step. Never
   put it in a runner's `env` or `docker.env`, or in a file that a step can read.

To check it:

1. Open `public_url` through the proxy. Jidoka opens signed in, with no sign-in screen, and the
   control plane's log has `auth.login.succeeded` with `"method":"proxy"`.
2. On the machine that runs Jidoka, send the header without the secret:
   `curl -s -H 'X-Forwarded-Email: you@example.com' -H 'Content-Type: application/json' -d '{}' http://127.0.0.1:7331/api/jidoka.v1.IdentityService/GetMe`.
   The answer is `unauthenticated`, and the log has `auth.login.denied` with the reason
   `wrong_secret`, or `untrusted_sender` when `127.0.0.1` is not a trusted proxy.
3. Name another member in the header through the proxy. Copy the proxy's sign-in cookie from your
   browser, then send the header with that member's email or ID through `public_url`:
   `curl -s -H 'Cookie: <the proxy's cookie>' -H 'X-Forwarded-Email: someone-else@example.com' -H 'Content-Type: application/json' -d '{}' https://jidoka.example.net/api/jidoka.v1.IdentityService/GetMe`.
   The answer names you, or Jidoka refuses it and the log has `auth.login.denied` with the reason
   `several_values`. Send it again without the cookie. That answer names nobody. If either answer
   names the other member, the proxy passes on the browser's copy of the header. Fix the proxy
   before anyone uses it.

### How the header is trusted

- **The secret proves the proxy.** An address cannot prove it, because whatever shares the
  proxy's address connects from it too. Examples are the agent steps that
  [Trust only your proxy](#trust-only-your-proxy) lists, or a peer that software in front forwards
  to loopback, as in the first known trap below. So the header counts only on a request that
  carries the secret. When `trusted_proxies` lists any address, the request must also come from
  one of them. The secret protects the header and nothing else. An address in `trusted_proxies`
  still lets whatever connects from it name any address in `X-Forwarded-For`, which can lock a
  person out of signing in. Jidoka removes the header and the secret from every request before
  it reads anything else. Jidoka ignores a header
  from any other sender, and the log records `auth.login.denied` with
  `"reason":"untrusted_sender"` or `"wrong_secret"`.
- **It names a member, and never adds one.** People become members when they accept an invite
  with GitHub, or as `auth.bootstrap_admin`, which records their GitHub user ID and email. Jidoka
  refuses a person that the header names in any of these cases: the person is not a member, is
  turned off, or shares an email with another active member. The sign-in screen says why, and the
  log records `auth.login.denied`.
- **`github-id` is the surer match, because an ID never changes hands.** GitHub never gives a
  user ID to anyone else. Someone can rename a login, and then someone else can take it. So
  Jidoka never matches a login. An email is only as sure as the proxy's sign-in. Use `email` only when that sign-in
  checks that the person reads the address, and your organization never gives an address to
  someone else. Turn a member off when they leave. Jidoka takes an email from the header only in
  ASCII, and lowers only `A` to `Z`, so a look-alike letter such as `İ` never stands for `i`.
- **Jidoka checks it on every request.** Jidoka makes no session from it, so the proxy's sign-in
  is the session. Sign out at the proxy, because Jidoka shows no Sign out. When you turn a member
  off or give them another role, Jidoka refuses or changes their next request.
- **The person the proxy names is the only one a browser can be.** While the proxy names someone,
  a session cookie in the same browser does not count. On a shared browser, it can be another
  person's cookie. A token in the `Authorization` header still counts. So the CLI, runners and
  MCP clients work through the proxy with their own tokens.
- **It is not GitHub sign-in.** A `public_url` other than loopback still needs
  `auth.github.enabled` or `auth.allow_token_only_public`. Keep GitHub sign-in on while people
  still need to join, because a person accepts an invite with GitHub.

## Known traps

These are known ways for the checks to fail. The examples here have no tests, and vendors change
their defaults, so trust the checks.

| Trap | Breaks | Seen with |
| --- | --- | --- |
| Software in front that runs in userspace forwards a connection to its own address on port `7331` to `127.0.0.1:7331`, so peers skip the proxy | Point 5, check 2 | Tailscale's container image, whose default is `TS_USERSPACE=true`. Run it with a TUN device, or allow peers only the HTTPS port in the network's access rules |
| The network's default access rules let every member reach every device | Check 3 | Tailscale's default policy, and any network shared with other people |
| The same name is published to the internet | Check 3 | Tailscale Funnel, and a tunnel turned on for a private name. Never with `allow_token_only_public` |
| The certificate covers only the network's own name for the machine | Point 1, check 1 | `tailscale serve`, which serves `<machine>.<tailnet>.ts.net`. Set `public_url` to that name |
| The proxy sends the target's name as Host | Point 2 | NetBird's reverse proxy, unless "Pass Host Header" is on |
| The proxy passes on the client's `X-Forwarded-For` and appends nothing | Point 4, check 4 | nginx with `proxy_pass` alone. Add `proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;` |
| The software in front forgets its identity on restart, so the address changes | Check 1 | Containers whose state is not on a volume, such as Tailscale's without `TS_STATE_DIR` |
| A port published only on `127.0.0.1` is reachable from the network | Point 5, check 2 | Docker before 28.3.3 (CVE-2025-54388). Use a current Docker |
| A response that sends nothing for a while is closed | Check 5, only when the timeout is under 30 seconds | Cloudflare, after about two minutes. The job pages' responses send a heartbeat every 30 seconds while they have nothing else to send, so the pages stay open behind it |
| The proxy cannot add a header of your own, so it cannot send the secret | Signing in at the proxy | `tailscale serve`. Put a reverse proxy that can add one behind it |

A certificate for a name puts the name in public Certificate Transparency logs. So the names of
private machines become public. Use a name that says nothing that you would not publish, or a
wildcard certificate. Some networks issue a certificate for their own names. Otherwise, use a
domain of your own whose record points at the private address. Get a certificate for it with an
ACME DNS challenge, which needs no inbound port.

A phone runs one VPN at a time. While a work VPN or another VPN app is on, a private network
that reaches Jidoka is off.

## Runners on other machines

A runner reaches the control plane at the address in its `runner.yaml` (`control_plane`). That
address does not have to be `public_url`. The runner holds one HTTP/2 stream open, and falls back
to long polling behind a proxy that speaks only HTTP/1.1 (see [the runner protocol](runner-protocol.md)). A private
network that both machines join is the simplest route: point `control_plane` at the `https://`
address the proxy serves on it.

## In a container

The [Docker image](docker.md) takes the variables. Its steps connect to Jidoka from `127.0.0.1`
and from the container's own address, so never trust either.

When what you chose in front runs on the host, publish Jidoka's port only on `127.0.0.1`, where
only the host reaches it. Leave `JIDOKA_TRUSTED_PROXIES` unset. The proxy then connects from
the gateway of Docker's network, and so does everything else on the host, as
[Trust only your proxy](#trust-only-your-proxy) describes. Every request counts as the gateway's
address. Then run the checks.

On a private network that only your devices join, with token sign-in:

```sh
docker run -d --name jidoka \
  -p 127.0.0.1:7331:7331 \
  -v jidoka-data:/data \
  -e JIDOKA_PUBLIC_URL=https://jidoka.example.net \
  -e JIDOKA_ALLOW_TOKEN_ONLY_PUBLIC=true \
  -e GH_TOKEN="$(gh auth token)" -e CLAUDE_CODE_OAUTH_TOKEN \
  ghcr.io/leonberner/jidoka
```

To count each person by their own address, run the proxy in a container on a Docker network of
its own, and trust that container's address alone. Docker gives each container that asks for no
address a free one from the network's `--ip-range`. Give the proxy a fixed address outside that
range. Then no other container can take it, whichever starts first and however often they
restart.
Jidoka joins the network and publishes no port. Behind a tunnel or a reverse proxy that anyone can
reach, with GitHub sign-in:

```sh
docker network create --subnet 172.30.0.0/24 --ip-range 172.30.0.128/25 jidoka-front
docker run -d --name jidoka \
  --network jidoka-front --ip 172.30.0.3 \
  -v jidoka-data:/data \
  -e JIDOKA_PUBLIC_URL=https://jidoka.example.net \
  -e JIDOKA_TRUSTED_PROXIES=172.30.0.2 \
  -e JIDOKA_GITHUB_SIGNIN=true \
  -e GITHUB_OAUTH_CLIENT_ID -e GITHUB_OAUTH_CLIENT_SECRET \
  -e JIDOKA_BOOTSTRAP_ADMIN=github-id:<your GitHub user ID> \
  -e GH_TOKEN="$(gh auth token)" -e CLAUDE_CODE_OAUTH_TOKEN \
  ghcr.io/leonberner/jidoka
docker run -d --name proxy --network jidoka-front --ip 172.30.0.2 <your proxy and its options>
```

Have the proxy send requests to `http://jidoka:7331` and append the address it saw to
`X-Forwarded-For`. Trust `172.30.0.2` alone, not the network, because Jidoka's steps connect from
Jidoka's own address, `172.30.0.3`. `gh api users/<login> --jq .id` prints your GitHub
user ID.

You can also run the software in front as a container whose network Jidoka joins
(`network_mode: service:<name>`). The proxy and Jidoka's steps then share one network and both
connect from `127.0.0.1`, so leave `JIDOKA_TRUSTED_PROXIES` unset. The first known trap describes
this case too, so run check 2.

Jidoka is reachable only while the container runs and the machine is awake.
