# Reach Jidoka from another device

The control plane answers on one port, `7331`, and by default only to the machine it runs on. To
decide a gate from your phone or open a job from another computer, put something in front of
that port: a private network such as a mesh VPN, a tunnel, or a reverse proxy. Jidoka has no
plugin for any of them and relies on none. You choose one, tell Jidoka how it is reached, and
run the checks below to confirm the setup is safe.

## Tell Jidoka how it is reached

Set these in `config.yaml`, or in the environment, which is the easier place in a container,
since `/data/config.yaml` needs no edit. While a variable is set, the matching key in
`config.yaml` is ignored. The control plane reads them when it starts, so restart it after a
change.

| Setting | Environment | Set it to |
| --- | --- | --- |
| `server.public_url` | `JIDOKA_PUBLIC_URL` | The address you open in the browser, such as `https://jidoka.example.net`. It must be `https://` unless it is loopback (`localhost`, `127.0.0.1` or `[::1]`), and the certificate in front must cover its name |
| `server.trusted_proxies` | `JIDOKA_TRUSTED_PROXIES` | The address the proxy in front connects to Jidoka from, such as `127.0.0.1` for a tunnel client or reverse proxy on the same machine, or a list of them. Leave it empty when nothing in front adds `X-Forwarded-For`: a VPN that only carries packets is not a proxy |
| `server.trusted_proxy_hops` | `JIDOKA_TRUSTED_PROXY_HOPS` | How many HTTP proxies that add `X-Forwarded-For` a request passes through, the last of them in `trusted_proxies`. `1`, the default, for one tunnel client or reverse proxy |
| `server.listen` | `JIDOKA_LISTEN` | Where Jidoka listens. Leave the default unless the proxy cannot reach it there |
| `auth.github.enabled` | `JIDOKA_GITHUB_SIGNIN` | `true` to sign in with GitHub. Needs `GITHUB_OAUTH_CLIENT_ID` and `GITHUB_OAUTH_CLIENT_SECRET` from a GitHub OAuth app whose callback is `<public_url>/auth/github/callback`. Turns token sign-in off unless `auth.disable_token_signin` says otherwise |
| `auth.allow_token_only_public` | `JIDOKA_ALLOW_TOKEN_ONLY_PUBLIC` | `true` to sign in with only a token at an address other than loopback. Only when the address is on a private network that the internet cannot reach and only your devices may use |

The control plane refuses to start when:

- `public_url` is not loopback and not `https://`;
- `public_url` is not loopback and neither GitHub sign-in nor `allow_token_only_public` is on; or
- `listen` is not loopback and `public_url` is not set, unless `allow_token_only_public` is on.
  Without `public_url` it cannot tell its own name from another, so it would answer to any.

Which sign-in fits depends on who can reach the address:

| What is in front | Who can reach the address | Sign in with |
| --- | --- | --- |
| A private network (mesh VPN) with an HTTPS proxy on it | Only the devices the network's access rules allow | A token (`allow_token_only_public`) or GitHub |
| A tunnel with a sign-in of its own in front | Anyone, after the tunnel's sign-in | GitHub |
| A reverse proxy on a server, or a tunnel without a sign-in | Anyone | GitHub |

A proxy that asks you to sign in first, such as a zero trust gateway, adds a layer. Jidoka still
asks who you are, because its roles decide what you may do. Runners, the CLI and MCP clients
cannot pass a sign-in page in a browser, so let them through with the gateway's machine
credentials, not by exempting a path.

## What the thing in front must do

Anything that does these five things works:

1. **Serve HTTPS with a certificate your devices trust, for the name in `public_url`.** A
   self-signed certificate makes every device warn, unless you install your own certificate
   authority on each of them.
2. **Forward requests to Jidoka with the Host of `public_url` or of `localhost`.** Jidoka answers
   only to those names, so a page whose URL names another host cannot be used to reach it (DNS
   rebinding). A request under another name gets `421 Misdirected Request`, except that a
   control plane listening on all addresses, as in the Docker image, sends a browser on to
   `public_url`.
3. **Pass a response on while it is still open.** The job pages update through responses that stay
   open as long as the page does. A proxy that holds a response back until it ends leaves the pages
   stale. When a proxy closes one after a timeout, the web app opens it again, waiting up to 30
   seconds between tries.
4. **Add `X-Forwarded-For`.** The sign-in limit and the audit log count by the address of the
   person, which Jidoka takes from that header, `trusted_proxy_hops` entries from its right, but
   only on a request from an address in `trusted_proxies`. Any other request counts as the address
   that sent it, and the log says once that Jidoka ignored its header, and from which address.
5. **Be the only way in.** A request that reaches Jidoka's port without passing through the proxy
   skips the proxy's HTTPS. If it arrives from the proxy's address, it can also claim any address
   in `X-Forwarded-For`. Listening on `127.0.0.1` is not always enough: software in front that
   shares Jidoka's network can forward its own address's port to loopback, so a peer arrives from
   `127.0.0.1` like the proxy does. Check 2 below tells you.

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
   only your own devices may reach the address.
4. **Addresses.** Sign in, then find the `auth.login.succeeded` line in the control plane's log.
   Its `ip` is your device's address on that network, not the proxy's and not `127.0.0.1`, and its
   `peer` is the proxy's. If `ip` is the proxy's, put the address the log says Jidoka ignored
   `X-Forwarded-For` from in `trusted_proxies`, or raise `trusted_proxy_hops`; if it is an address
   you did not use, lower it.
5. **Live pages.** Open a running job and leave the page alone for five minutes. Its log keeps
   growing without a reload.

## Known traps

These are the ways the checks have been seen to fail. The examples are not tested here, and
vendors change their defaults, so the checks are what to trust.

| Trap | Breaks | Seen with |
| --- | --- | --- |
| Software in front that runs in userspace forwards a connection to its own address on port `7331` to `127.0.0.1:7331`, so peers skip the proxy | Point 5, check 2 | Tailscale's container image, whose default is `TS_USERSPACE=true`. Run it with a TUN device, or allow peers only the HTTPS port in the network's access rules |
| The network's default access rules let every member reach every device | Check 3 | Tailscale's default policy, and any network shared with other people |
| The same name is published to the internet | Check 3 | Tailscale Funnel, and a tunnel turned on for a private name. Never with `allow_token_only_public` |
| The certificate covers only the network's own name for the machine | Point 1, check 1 | `tailscale serve`, which serves `<machine>.<tailnet>.ts.net`. Set `public_url` to that name |
| The proxy sends the target's name as Host | Point 2 | NetBird's reverse proxy, unless "Pass Host Header" is on |
| The software in front forgets its identity on restart, so the address changes | Check 1 | Containers whose state is not on a volume, such as Tailscale's without `TS_STATE_DIR` |
| A port published only on `127.0.0.1` is reachable from the network | Point 5, check 2 | Docker before 28.3.3 (CVE-2025-54388). Use a current Docker |
| An idle response is closed after a timeout | Check 5 | Cloudflare closes a response that sends no data for about two minutes. The page opens it again |

A certificate for a name puts the name in public Certificate Transparency logs, so the names of
private machines become public. Use a name that says nothing you would not publish, or a
wildcard certificate. Some networks issue a certificate for their own names; otherwise, use a
domain of your own whose record points at the private address, and get a certificate for it
with an ACME DNS challenge, which needs no inbound port.

A phone runs one VPN at a time. While a work VPN or another VPN app is on, a private network
that reaches Jidoka is off.

## Runners on other machines

A runner reaches the control plane at the address in its `runner.yaml` (`control_plane`), which
need not be `public_url`. It holds one HTTP/2 stream open, and falls back to long polling behind a
proxy that speaks only HTTP/1.1 (see [the runner protocol](runner-protocol.md)). A private
network that both machines join is the simplest route: point `control_plane` at the `https://`
address the proxy serves on it.

## In a container

The [Docker image](docker.md) takes the variables. Run what you chose in front of it on the host,
and publish Jidoka's port only on `127.0.0.1`, where only the host reaches it. A proxy on the host
then connects from the gateway of Docker's network, `172.17.0.1` on the default one, so that is the
address to trust; if the log names another, trust that one. Then run the checks.

On a private network that only your devices join, with token sign-in:

```sh
docker run -d --name jidoka \
  -p 127.0.0.1:7331:7331 \
  -v jidoka-data:/data \
  -e JIDOKA_PUBLIC_URL=https://jidoka.example.net \
  -e JIDOKA_TRUSTED_PROXIES=172.17.0.1 \
  -e JIDOKA_ALLOW_TOKEN_ONLY_PUBLIC=true \
  -e GH_TOKEN="$(gh auth token)" -e CLAUDE_CODE_OAUTH_TOKEN \
  ghcr.io/leonberner/jidoka
```

Behind a tunnel or a reverse proxy that anyone can reach, with GitHub sign-in:

```sh
docker run -d --name jidoka \
  -p 127.0.0.1:7331:7331 \
  -v jidoka-data:/data \
  -e JIDOKA_PUBLIC_URL=https://jidoka.example.net \
  -e JIDOKA_TRUSTED_PROXIES=172.17.0.1 \
  -e JIDOKA_GITHUB_SIGNIN=true \
  -e GITHUB_OAUTH_CLIENT_ID -e GITHUB_OAUTH_CLIENT_SECRET \
  -e JIDOKA_BOOTSTRAP_ADMIN=github-id:<your GitHub user ID> \
  -e GH_TOKEN="$(gh auth token)" -e CLAUDE_CODE_OAUTH_TOKEN \
  ghcr.io/leonberner/jidoka
```

`gh api users/<login> --jq .id` prints your GitHub user ID. You can also run the software in front
as a container whose network Jidoka joins (`network_mode: service:<name>`). Then it connects from
`127.0.0.1`, so trust that, and it shares Jidoka's network, which is the case the first known trap
describes, so run check 2.

Jidoka is reachable only while the container runs and the machine is awake.
