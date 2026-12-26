# Reach Tsune from another device

The control plane answers on one port, `7331`, and by default only to the machine that it runs
on. To decide a gate from your phone or open a job from another computer, put something in front
of that port. It can be a private network such as a mesh VPN, a tunnel, or a reverse proxy. Tsune
has no plugin for any of them and relies on none. You choose one, tell Tsune how people reach it,
and run the checks to confirm that the setup is safe.

## Set it up

1. Choose what goes in front, and the sign-in that fits it, from
   [Sign-in for each setup](#sign-in-for-each-setup).
2. Set up the thing in front so that it meets the
   [requirements for the thing in front](#requirements-for-the-thing-in-front).
3. Set the [reach settings](#reach-settings) in `config.yaml` or in the environment.
4. Restart the control plane. It reads these settings only when it starts.
5. Run the checks in [Check your setup](#check-your-setup).

## Run it in a container

The [Docker image](docker.md) takes the reach settings as variables. Its steps connect to Tsune
from `127.0.0.1` and from the container's own address, so never trust either address.

### With the proxy on the host

Use this setup when what you chose in front runs on the host. Every request then counts as the
gateway of Docker's network, so everyone shares one sign-in limit.

1. Publish Tsune's port only on `127.0.0.1`, where only the host reaches it.
2. Leave `TSUNE_TRUSTED_PROXIES` unset. The proxy connects from the gateway of Docker's network,
   and so does everything else on the host.
   [Trust only your proxy](#trust-only-your-proxy) says why.
3. Start the container. On a private network that only your devices join, with token sign-in,
   the command is:

   ```sh
   docker run -d --name tsune \
     -p 127.0.0.1:7331:7331 \
     -v tsune-data:/data \
     -e TSUNE_PUBLIC_URL=https://tsune.example.net \
     -e TSUNE_ALLOW_TOKEN_ONLY_PUBLIC=true \
     -e GH_TOKEN="$(gh auth token)" -e CLAUDE_CODE_OAUTH_TOKEN \
     ghcr.io/leonberner/tsune
   ```

4. Run the checks in [Check your setup](#check-your-setup).

### With the proxy in a container of its own

Use this setup to count each person by their own address. The proxy runs in a container on a
Docker network of its own, with a fixed address outside the network's `--ip-range`. Tsune trusts
that address alone. Tsune joins the network and publishes no port.

Behind a tunnel or a reverse proxy that anyone can reach, with GitHub sign-in, these commands
create the network, start Tsune and start the proxy:

```sh
docker network create --subnet 172.30.0.0/24 --ip-range 172.30.0.128/25 tsune-front
docker run -d --name tsune \
  --network tsune-front --ip 172.30.0.3 \
  -v tsune-data:/data \
  -e TSUNE_PUBLIC_URL=https://tsune.example.net \
  -e TSUNE_TRUSTED_PROXIES=172.30.0.2 \
  -e TSUNE_GITHUB_SIGNIN=true \
  -e GITHUB_OAUTH_CLIENT_ID -e GITHUB_OAUTH_CLIENT_SECRET \
  -e TSUNE_BOOTSTRAP_ADMIN=github-id:<your GitHub user ID> \
  -e GH_TOKEN="$(gh auth token)" -e CLAUDE_CODE_OAUTH_TOKEN \
  ghcr.io/leonberner/tsune
docker run -d --name proxy --network tsune-front --ip 172.30.0.2 <your proxy and its options>
```

1. Run the commands, with your proxy's image and options in the last one.
   `gh api users/<login> --jq .id` prints your GitHub user ID.
2. Make the proxy send requests to `http://tsune:7331`, and append the address that it saw to
   `X-Forwarded-For`.
3. Run the checks in [Check your setup](#check-your-setup).

Trust `172.30.0.2` alone, not the network. Tsune's own address, `172.30.0.3`, is one that its
steps connect from. Docker gives each container that asks for no address a free one from the
network's `--ip-range`. No other container can then take the proxy's fixed address, whichever
container starts first and how often they restart.

### With Tsune in the network of the software in front

You can also run the software in front as a container whose network Tsune joins
(`network_mode: service:<name>`).

1. Leave `TSUNE_TRUSTED_PROXIES` unset. The proxy and Tsune's steps share one network, and both
   connect from `127.0.0.1`.
2. Run the checks in [Check your setup](#check-your-setup). Check 2 matters most here, because
   the first of the [known traps](#known-traps) describes this case.

## Check your setup

Run these checks from another device on the same network or tunnel, such as your phone. They hold
for any VPN, tunnel or proxy. Each check fails when one of the
[requirements](#requirements-for-the-thing-in-front) does not hold.

1. Open `public_url`. The page loads with no certificate warning, so HTTPS works.
2. Find every address that the machine or container has on that network. For each, open
   `http://<address>:7331/healthz` with a short timeout, such as
   `curl -m 5 http://100.101.102.103:7331/healthz`. Each one must fail to connect, because an
   answer means that people can reach Tsune around the proxy.
3. With token sign-in only, turn the private network off on the phone, and open `public_url` over
   mobile data. It does not load.
4. With token sign-in only, read the network's access rules. Only your own devices can reach the
   address.
5. Do the steps in [Check the addresses](#check-the-addresses).
6. Open a running job, and leave the page alone for five minutes. Its log keeps growing without a
   reload, so the page stays live.

## Check the addresses

The address of the person counts for the sign-in limit and the audit log. This check shows which
address Tsune uses. `peer` is not always the proxy's own address. Behind a port that Docker
publishes, `peer` is the gateway of Docker's network, such as `172.17.0.1`. Every process on the
host connects from it, so never trust it.

1. Sign in, and find the `auth.login.succeeded` line in the control plane's log. Its `peer` is the
   address that connected to Tsune.
2. If `trusted_proxies` is empty, its `ip` is the same as `peer`, and everyone shares one sign-in
   limit. That setup is safe, and the check ends here.
3. To count each person by their own address, put the proxy on a network of its own. See
   [With the proxy in a container of its own](#with-the-proxy-in-a-container-of-its-own).
4. Add the proxy's address to `trusted_proxies`, and restart Tsune.
5. From the device, send a request through the proxy that names an address that you do not use.
   With GitHub sign-in:

   ```sh
   curl -H 'X-Forwarded-For: 192.0.2.1' https://tsune.example.net/auth/github/callback
   ```

   With token sign-in:

   ```sh
   curl -H 'X-Forwarded-For: 192.0.2.1' -H 'Content-Type: application/json' -d '{"token":"wrong"}' \
     https://tsune.example.net/api/tsune.v1.IdentityService/SignIn
   ```

6. Find the `auth.login.denied` line that the request left. Its `ip` must be your device's
   address.

If `ip` is wrong, fix the proxy or the setting:

- **`ip` is `192.0.2.1`.** Tsune believed the address that you named, so anyone can name any
  address. Either the proxy passes on the header that it got, or `trusted_proxies` holds your
  device's address. Make the proxy append the address that it saw, as nginx does with
  `proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;`. Keep only the addresses of
  proxies in `trusted_proxies`.
- **`ip` is still the proxy's address.** The proxy adds no header, so trusting it changes nothing.
  Make the proxy append the address that it saw, or remove its address from `trusted_proxies`.

## Sign people in at the proxy

Some proxies sign a person in before the person reaches Tsune. They pass on who that person is
in a request header, such as `X-Forwarded-Email`. Tsune can sign the person in as the member that
the header names, so nobody types a token.

Use `github-id` only with a header that holds the GitHub user ID. Never use it with a header that
holds a login, even a login that is a number. A person can rename their GitHub login to another
member's user ID, and would then sign in as that member. For example, oauth2-proxy with GitHub
puts the login in `X-Forwarded-User` and the email in `X-Forwarded-Email`. Use `X-Forwarded-Email`
with `match: email` there.

1. Set `auth.proxy.header`, `auth.proxy.match` and `TSUNE_PROXY_SECRET`, as in
   [Proxy sign-in settings](#proxy-sign-in-settings).
2. If the proxy runs on another machine, list its address in `server.trusted_proxies`. Then a
   secret that leaks is not enough on its own.
3. If the proxy runs on Tsune's own machine, leave `server.trusted_proxies` empty. If Tsune
   trusts loopback, every local process can name any address in `X-Forwarded-For`. Agent steps
   can too, and the secret does not prevent that.
4. Restart the control plane.
5. Make the proxy set the header to the person that it signed in, on every request. The header
   must replace any copy that the browser sent. This includes the paths that the proxy lets
   through without a sign-in, such as paths for runners and the CLI.
6. Make the proxy add `Tsune-Proxy-Secret: <the secret>` to every request that it passes to
   Tsune.
7. Give the secret to the proxy and the control plane only, never to a runner or a step. Never put
   it in a runner's `env` or `docker.env`, or in a file that a step can read.

A proxy that adds a second copy of the header makes Tsune sign in nobody. A proxy that passes on
the browser's copy lets anyone sign in as any member.

## Check the proxy sign-in

1. Open `public_url` through the proxy. Tsune opens signed in, with no sign-in screen. The
   control plane's log has `auth.login.succeeded` with `"method":"proxy"`.
2. On the machine that runs Tsune, send the header without the secret:

   ```sh
   curl -s -H 'X-Forwarded-Email: you@example.com' -H 'Content-Type: application/json' -d '{}' http://127.0.0.1:7331/api/tsune.v1.IdentityService/GetMe
   ```

   The answer is `unauthenticated`. The log has `auth.login.denied` with the reason
   `wrong_secret`, or `untrusted_sender` when `127.0.0.1` is not a trusted proxy.
3. Copy the proxy's sign-in cookie from your browser.
4. Send a request through `public_url` with the cookie and another member's email or ID in the
   header:

   ```sh
   curl -s -H 'Cookie: <the proxy's cookie>' -H 'X-Forwarded-Email: someone-else@example.com' -H 'Content-Type: application/json' -d '{}' https://tsune.example.net/api/tsune.v1.IdentityService/GetMe
   ```

   The answer names you. Or Tsune refuses it, and the log has `auth.login.denied` with the
   reason `several_values`.
5. Send the same request again without the cookie. The answer names nobody.

If either answer names the other member, the proxy passes on the browser's copy of the header.
Fix the proxy before anyone uses it.

## Reach settings

Set these in `config.yaml` or in the environment. In a container the environment is the easier
place, because `/data/config.yaml` then needs no edit. While a variable is set, the control plane
ignores the matching key in `config.yaml`.

| Setting | Environment | Set it to |
| --- | --- | --- |
| `server.public_url` | `TSUNE_PUBLIC_URL` | The address that you open in the browser, such as `https://tsune.example.net`. It must be `https://` unless it is loopback (`localhost`, `127.0.0.1` or `[::1]`). The certificate in front must cover its name |
| `server.trusted_proxies` | `TSUNE_TRUSTED_PROXIES` | The address, or a list of the addresses, that the proxy in front connects to Tsune from. List only an address that code you do not trust cannot connect from. See [Trust only your proxy](#trust-only-your-proxy). Leave it empty when nothing in front adds `X-Forwarded-For`, such as a VPN that only carries packets. Also leave it empty when the proxy has no address of its own |
| `server.listen` | `TSUNE_LISTEN` | Where Tsune listens. Keep the default unless the proxy cannot reach Tsune there |
| `auth.github.enabled` | `TSUNE_GITHUB_SIGNIN` | `true` to sign in with GitHub. It needs `GITHUB_OAUTH_CLIENT_ID` and `GITHUB_OAUTH_CLIENT_SECRET` from a GitHub OAuth app whose callback is `<public_url>/auth/github/callback`. It turns token sign-in off unless `auth.disable_token_signin` says otherwise |
| `auth.allow_token_only_public` | `TSUNE_ALLOW_TOKEN_ONLY_PUBLIC` | `true` to sign in with only a token at an address that is not loopback. Use it only when the address is on a private network that the internet cannot reach and that only your devices can use |

The control plane refuses to start in these cases:

- `public_url` is not loopback and not `https://`.
- `public_url` is not loopback, and neither GitHub sign-in nor `allow_token_only_public` is on.
- `listen` is not loopback and `public_url` is not set, unless `allow_token_only_public` is on.
  Without `public_url` the control plane cannot tell its own name from another, so it would
  answer to any name.

## Sign-in for each setup

Which sign-in fits depends on who can reach the address.

| What is in front | Who can reach the address | Sign in with |
| --- | --- | --- |
| A private network (mesh VPN) with an HTTPS proxy on it | Only the devices that the network's access rules allow | A token (`allow_token_only_public`) or GitHub |
| A tunnel with a sign-in of its own in front | Anyone, after the tunnel's sign-in | GitHub |
| A reverse proxy on a server, or a tunnel without a sign-in | Anyone | GitHub |

A proxy that asks you to sign in first, such as a zero trust gateway, adds a layer. Tsune still
asks who you are, because its roles decide what you can do. The exception is a proxy that tells
Tsune who you are, as in [Sign people in at the proxy](#sign-people-in-at-the-proxy). Runners
and the CLI cannot pass a sign-in page in a browser. Let them through with the
gateway's machine credentials, not by exempting a path.

## Requirements for the thing in front

Anything that meets these five requirements works.

- **HTTPS.** Serve HTTPS with a certificate that your devices trust, for the name in
  `public_url`. A self-signed certificate makes every device warn, unless you install your own
  certificate authority on each device.
- **Host.** Forward requests to Tsune with the Host of `public_url` or of `localhost`. Tsune
  answers only to those names, so a page whose URL names another host cannot reach it (DNS
  rebinding). A request under another name gets `421 Misdirected Request`, also with a token. A
  control plane that listens on all addresses, as in the Docker image, sends a browser on to
  `public_url` instead. There, a request with a token can also name an IP address.
- **Open responses.** Pass a response on while it is still open. The job pages update through
  responses that stay open as long as the page does. A proxy that holds a response back until it
  ends leaves the pages stale.
- **`X-Forwarded-For`.** Append the address that the proxy saw to `X-Forwarded-For`. A proxy that
  passes on the header that it got, and appends nothing, lets anyone name any address. Trust such
  a proxy only after [Check the addresses](#check-the-addresses).
- **The only way in.** Make the proxy the only way to reach Tsune's port. Check 2 in
  [Check your setup](#check-your-setup) tells you.

## Known traps

These are the ways that the checks failed in practice. Nobody tests the examples here, and
vendors change their defaults, so trust the checks.

| Trap | Breaks | Seen with |
| --- | --- | --- |
| Software in front that runs in userspace forwards a connection to its own address on port `7331` to `127.0.0.1:7331`, so peers skip the proxy | The only way in, check 2 | Tailscale's container image, whose default is `TS_USERSPACE=true`. Run it with a TUN device, or allow peers only the HTTPS port in the network's access rules |
| The network's default access rules let every member reach every device | Check 4 | Tailscale's default policy, and any network shared with other people |
| The same name is published to the internet | Check 3 | Tailscale Funnel, and a tunnel turned on for a private name. Never with `allow_token_only_public` |
| The certificate covers only the network's own name for the machine | HTTPS, check 1 | `tailscale serve`, which serves `<machine>.<tailnet>.ts.net`. Set `public_url` to that name |
| The proxy sends the target's name as Host | Host | NetBird's reverse proxy, unless "Pass Host Header" is on |
| The proxy passes on the client's `X-Forwarded-For` and appends nothing | `X-Forwarded-For`, check the addresses | nginx with `proxy_pass` alone. Add `proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;` |
| The software in front forgets its identity on restart, so the address changes | Check 1 | Containers whose state is not on a volume, such as Tailscale's without `TS_STATE_DIR` |
| A port published only on `127.0.0.1` is reachable from the network | The only way in, check 2 | Docker before 28.3.3 (CVE-2025-54388). Use a current Docker |
| A response that sends nothing for a while is closed | Check 6, only when the timeout is under 30 seconds | Cloudflare, after about two minutes. The job pages' responses send a heartbeat every 30 seconds while they have nothing else to send, so the pages stay open behind it |
| The proxy cannot add a header of your own, so it cannot send the secret | Signing in at the proxy | `tailscale serve`. Put a reverse proxy that can add one behind it |

## Proxy sign-in settings

| Setting | Environment | Set it to |
| --- | --- | --- |
| `auth.proxy.header` | `TSUNE_PROXY_HEADER` | The header in which the proxy names the person |
| `auth.proxy.match` | `TSUNE_PROXY_MATCH` | `email` when the header holds the person's email, which is what common proxies send. `github-id` only when you know that the header holds their GitHub user ID. There is no default |
| None, it is a secret | `TSUNE_PROXY_SECRET` | At least 32 random characters, such as the output of `openssl rand -hex 32` |

The control plane refuses to start without the match and the secret. It also refuses to start
with `github-id` and one of these headers, which hold a login at the common proxies:
`X-Forwarded-User`, `X-Auth-Request-User`, `Remote-User` or `X-Forwarded-Preferred-Username`. It
checks the header's name only, so a proxy that puts a login under any other name gets past this
check. Choose `github-id` only when you know what the header holds.

## How it works

### Trust only your proxy

Tsune believes an `X-Forwarded-For` entry only when an address in `trusted_proxies` wrote it.
Anything that connects to Tsune from a trusted address can write any entry, so it can name any
address. It can then spend the sign-in attempts of a person's address and lock that person out. It
can also hide behind another address in the audit log.

List an address only if code that you do not trust cannot connect from it. Agent steps are such
code, and they share an address with a proxy in these ways:

- The steps of a runner with isolation `none` or `process` share the network of its machine. On
  the proxy's machine, they connect from `127.0.0.1` as the proxy does.
- In the [Docker image](docker.md), the steps share the container's network. They connect from
  `127.0.0.1` and from the container's own address.
- Every process on a host reaches a port published on the host's `127.0.0.1` from the gateway of
  Docker's network, `172.17.0.1` on the default network. A container that can reach the host's
  loopback reaches the port from there too. The Docker image's own steps do that through
  `host.lima.internal` with Colima.

Instead, give the proxy an address of its own. Run it in a container with a fixed address on a
Docker network of its own. Keep that address out of the network's `--ip-range`, so that Docker
gives it to no other container. Trust that address alone, as in
[With the proxy in a container of its own](#with-the-proxy-in-a-container-of-its-own). Or leave
`trusted_proxies` empty. Every request then counts as the proxy's address, so everyone shares one
sign-in limit, and the audit log names the proxy.

Listening on `127.0.0.1` is not always enough to make the proxy the only way in. Software in front
that shares Tsune's network can forward its own address's port to loopback. A peer then arrives
from `127.0.0.1`, as the proxy does. A request that reaches Tsune's port without the proxy skips
the proxy's HTTPS. If it arrives from an address in `trusted_proxies`, it can also name any address
in `X-Forwarded-For`.

### How Tsune reads the person's address

The sign-in limit and the audit log count by the address of the person. Tsune reads it from
`X-Forwarded-For`, but only on a request from an address in `trusted_proxies`. It reads the header
from the right, passes over each entry that is in `trusted_proxies`, and takes the first entry
that is not. Any other request counts as the address that sent it. The log names each of the first
eight such senders once.

Tsune warns at start about an entry in `trusted_proxies` that holds an address of its own machine
or container, loopback included. It also warns about its gateway, and about any range wider than
one address.

With token sign-in only, Tsune looks up the name in `public_url` when it starts. It logs a warning
when the name resolves to a public address. It asks the resolver of its own machine, and a private
network can give that resolver a different answer than the internet gets. A start without the
warning does not prove that the name is private.

### Live pages

Each response that keeps a job page live sends a message at least every 30 seconds. A proxy that
closes an idle response after a longer timeout therefore leaves it open. When a proxy closes one
anyway, the web app opens it again, and waits up to 30 seconds between tries.

### How the header is trusted

- **The secret proves the proxy.** An address cannot prove it. Whatever shares the proxy's address
  connects from it too, such as the agent steps that [Trust only your proxy](#trust-only-your-proxy)
  lists. A peer that software in front forwards to loopback does too, as in the first of the
  [known traps](#known-traps). The header therefore counts only on a request that carries the
  secret. When `trusted_proxies` lists any address, the header also counts only from one of them.
- **The secret protects the header and nothing else.** An address in `trusted_proxies` still lets
  whatever connects from it name any address in `X-Forwarded-For`. That can lock a person out of
  signing in. Tsune removes the header and the secret from every request before it reads anything
  else. It ignores a header from any other sender, and logs `auth.login.denied` with
  `"reason":"untrusted_sender"` or `"wrong_secret"`.
- **It names a member, and never adds one.** People become members when they accept an invite
  with GitHub, or as `auth.bootstrap_admin`, which records their GitHub user ID and email. Tsune
  refuses a person whom the header names if the person is not a member or is turned off. It also
  refuses a person who shares an email with another active member. The sign-in screen says why,
  and the log records `auth.login.denied`.
- **`github-id` is the surer match, because an ID never changes hands.** GitHub never gives a
  user ID to anyone else. A login can be renamed and then taken by someone else, so Tsune never
  matches a login. An email is only as sure as the proxy's sign-in. Use `email` only when that
  sign-in checks that the person reads the address, and your organization never gives an address
  to someone else.
- **Tsune matches an email strictly.** It takes an email from the header only in ASCII, and
  lowers only `A` to `Z`. A look-alike letter such as `İ` never stands for `i`. Turn a member off
  when they leave.
- **It is checked on every request.** Tsune makes no session from it, so the proxy's sign-in is
  the session. Sign out at the proxy, because Tsune shows no Sign out. A member who is turned
  off, or given another role, is refused or changed on their next request.
- **The person that the proxy names is the only one a browser can be.** A session cookie in the
  same browser does not count while the proxy names someone, because on a shared browser it can be
  another person's. A token in the `Authorization` header still counts. The CLI and runners
  therefore work through the proxy with their own tokens.
- **It is not GitHub sign-in.** A `public_url` that is not loopback still needs
  `auth.github.enabled` or `auth.allow_token_only_public`. Keep GitHub sign-in on while people
  still need to join, because a person accepts an invite with GitHub.
- **Tsune warns about an empty list.** It warns at start when `trusted_proxies` is empty and it
  listens beyond loopback.

### Runners on other machines

A runner reaches the control plane at the address in its `runner.yaml` (`control_plane`). Use
`public_url`, or an IP address of the control plane that the runner can reach.
[Another name gets 421](runners.md#the-address-of-the-control-plane).

The runner holds one HTTP/2 stream open. Behind a proxy that speaks only HTTP/1.1, it falls back to
long polling (see [the runner protocol](runner-protocol.md)). A private network that both machines
join is the simplest route. Point `control_plane` at the `https://` address that the proxy serves on
it.

## Limits

- Tsune is reachable only while its machine is awake, and in a container only while the
  container runs.
- A phone runs one VPN at a time. While a work VPN or another VPN app is on, a private network
  that reaches Tsune is off.
- A certificate for a name puts the name in public Certificate Transparency logs, so the names of
  private machines become public. Use a name that says nothing that you would not publish, or a
  wildcard certificate.
- Some networks issue a certificate for their own names. Otherwise, use a domain of your own whose
  record points at the private address. Get a certificate for it with an ACME DNS challenge, which
  needs no inbound port.
