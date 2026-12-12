# Reach Jidoka from another device

The control plane answers on one port, `7331`, and by default only to the machine it runs on. To
decide a gate from your phone or open a job from another computer, put something in front of
that port: a private network such as a mesh VPN, a tunnel, or a reverse proxy. Jidoka has no
plugin for any of them. You choose one, and you tell Jidoka how it is reached.

## Tell Jidoka how it is reached

Set these in `config.yaml`, or in the environment, which is the easier place in a container,
since `/data/config.yaml` needs no edit. While a variable is set, the matching key in
`config.yaml` is ignored.

| Setting | Environment | Set it to |
| --- | --- | --- |
| `server.public_url` | `JIDOKA_PUBLIC_URL` | The address you open in the browser, such as `https://jidoka.example.net`. It must be `https://` unless it is loopback (`localhost`, `127.0.0.1` or `[::1]`) |
| `server.trusted_proxy_hops` | `JIDOKA_TRUSTED_PROXY_HOPS` | How many HTTP proxies a request passes through that add `X-Forwarded-For`: `1` for one tunnel client or reverse proxy. A VPN that only carries packets is not one. `0` when the browser's request reaches Jidoka itself |
| `server.listen` | `JIDOKA_LISTEN` | Where Jidoka listens. `127.0.0.1:7331` when the proxy runs on the same machine or in the same container network, so the proxy is the only way in |
| `auth.allow_token_only_public` | `JIDOKA_ALLOW_TOKEN_ONLY_PUBLIC` | `true` to sign in with a token at that address, only on a private network that only your devices join. Anywhere else, leave it `false` and turn on GitHub sign-in (`auth.github.enabled`, see [Configuration](configuration.md#control-plane-configyaml)). Its OAuth app's callback is `<public_url>/auth/github/callback` |

The control plane reads them when it starts, so restart it after a change. With a `public_url`
other than loopback, the control plane refuses to start without `https://`, or without GitHub
sign-in or `allow_token_only_public`.

## What the thing in front must do

Anything that does these five things works:

1. **Serve HTTPS with a certificate your devices trust.** A self-signed certificate does not do,
   because phones refuse it.
2. **Forward requests to port `7331` with the Host of `public_url` or of `localhost`.** Jidoka
   answers only to those names, so a page whose URL names another host cannot be used to reach it
   (DNS rebinding). A request under another name gets `421 Misdirected Request`, except that a
   control plane listening on all addresses, as in the Docker image, sends a browser on to
   `public_url`. Most proxies keep the Host they receive, and that is the one `public_url` names;
   one that rewrites it to `localhost:7331` works too.
3. **Pass a response on while it is still open.** The job pages update through responses that stay
   open as long as the page does. A proxy that holds a response back until it ends leaves the pages
   stale. HTTP/1.1 and HTTP/2 both work. When a proxy closes one after a timeout, the web app opens
   it again, waiting up to 30 seconds between tries.
4. **Add `X-Forwarded-For`, and be the only way in.** The sign-in limit and the audit log count by
   the address of the person, which Jidoka takes from that header, `trusted_proxy_hops` entries
   from its right. A request that reaches port `7331` without passing through the proxy writes
   that header itself, so it can claim any address. Keep the port closed to everything but the
   proxy: listen on `127.0.0.1:7331`, or publish the container's port only on `127.0.0.1`. With
   `trusted_proxy_hops` at `0` behind a proxy, every request seems to come from the proxy, and one
   person's failed sign-ins lock out everyone.
5. **Leave Jidoka's sign-in in place.** A proxy that asks you to sign in first, such as a zero
   trust gateway, adds a layer. Jidoka still asks who you are, because its roles decide what you
   may do.

## Runners on other machines

A runner reaches the control plane at the address in its `runner.yaml` (`control_plane`), which
need not be `public_url`. It holds one HTTP/2 stream open, and falls back to long polling behind a
proxy that speaks only HTTP/1.1 (see [the runner protocol](runner-protocol.md)). A private
network that both machines join is the simplest route: point `control_plane` at the `https://`
address the proxy serves on it.

## In a container

The [Docker image](docker.md) takes the variables. The examples below are for a private network
that only your devices join, so they sign in with a token. Behind a tunnel or a reverse proxy that
anyone can reach, leave `JIDOKA_ALLOW_TOKEN_ONLY_PUBLIC` out and turn on GitHub sign-in in
`/data/config.yaml` instead.

Run what you chose in front of Jidoka in one of two ways:

- **On the host.** The proxy runs on your machine and forwards to `127.0.0.1:7331`. The port is
  published only on `127.0.0.1`, so nothing else on the network reaches it:

  ```sh
  docker run -d --name jidoka \
    -p 127.0.0.1:7331:7331 \
    -v jidoka-data:/data \
    -e JIDOKA_PUBLIC_URL=https://jidoka.example.net \
    -e JIDOKA_TRUSTED_PROXY_HOPS=1 \
    -e JIDOKA_ALLOW_TOKEN_ONLY_PUBLIC=true \
    -e GH_TOKEN="$(gh auth token)" -e CLAUDE_CODE_OAUTH_TOKEN \
    ghcr.io/leonberner/jidoka
  ```

- **As a container beside it.** Jidoka joins that container's network, so it is on the private
  network only while both run, and the host publishes no port. That network is the private
  network itself, so Jidoka listens on `127.0.0.1` and only the proxy in the container reaches it:

  ```yaml
  services:
    access:                         # your VPN client, with its HTTPS proxy
      image: <its image>
      volumes: [access:/state]      # keeps its identity, so the address stays the same
    jidoka:
      image: ghcr.io/leonberner/jidoka
      network_mode: service:access
      volumes: [jidoka-data:/data]
      environment:
        JIDOKA_LISTEN: 127.0.0.1:7331
        JIDOKA_PUBLIC_URL: https://jidoka.example.net
        JIDOKA_TRUSTED_PROXY_HOPS: "1"
        JIDOKA_ALLOW_TOKEN_ONLY_PUBLIC: "true"
        GH_TOKEN: ${GH_TOKEN}
        CLAUDE_CODE_OAUTH_TOKEN: ${CLAUDE_CODE_OAUTH_TOKEN}
  volumes: { access: {}, jidoka-data: {} }
  ```

Jidoka is reachable only while the container runs and the machine is awake.

## Choosing what goes in front

These are kinds, with examples. Jidoka relies on nothing but the five points above, and the
examples are not tested here.

| Kind | Examples | Who can reach the address | Sign in with |
| --- | --- | --- | --- |
| Private network (mesh VPN) with an HTTPS proxy | Tailscale, NetBird, Headscale, WireGuard | Only your devices, with the network's app on | A token (`allow_token_only_public: true`) or GitHub |
| Tunnel with a sign-in in front | Cloudflare Tunnel with Access, Pangolin, NetBird's reverse proxy | Anyone, after the tunnel's sign-in | GitHub |
| Reverse proxy on a server | Caddy, nginx, Traefik | Anyone | GitHub |

A private network keeps Jidoka off the internet, and a phone needs only its app. The network
carries packets; something on it must still serve HTTPS and add `X-Forwarded-For`, such as the
network's own proxy or a reverse proxy beside Jidoka. Its own names often have no trusted
certificate. Some networks issue one for their names; otherwise, use a domain of your own whose
record points at the private address, and get a certificate for it with an ACME DNS challenge,
which needs no inbound port.
