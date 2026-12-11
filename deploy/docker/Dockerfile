FROM --platform=$BUILDPLATFORM golang:1.26.12-bookworm@sha256:3b99e9aac875be108f84977411858dff8155b1ee26f154a4c025139f7b3353ff AS build
ARG TARGETARCH
ARG VERSION=development
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux GOARCH=${TARGETARCH} go build -trimpath -ldflags="-X main.version=${VERSION}" -o /jidoka ./cmd/jidoka

FROM golang:1.26.12-bookworm@sha256:3b99e9aac875be108f84977411858dff8155b1ee26f154a4c025139f7b3353ff AS target-toolchain

# The runner image, ghcr.io/leonberner/jidoka-runner: what a Docker, Kubernetes
# or E2B runner runs each run in. Build it with --target runner.
FROM node:22.22.2-bookworm-slim@sha256:9f6d5975c7dca860947d3915877f85607946403fc55349f39b4bc3688448bb6e AS runner
ARG TARGETARCH
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates git curl python3 build-essential procps && rm -rf /var/lib/apt/lists/*
COPY deploy/kubernetes/agent-clis/package.json deploy/kubernetes/agent-clis/package-lock.json /opt/agent-clis/
RUN cd /opt/agent-clis \
    && npm ci --omit=dev --no-audit --no-fund \
    && ln -s /opt/agent-clis/node_modules/.bin/codex /usr/local/bin/codex \
    && ln -s /opt/agent-clis/node_modules/.bin/claude /usr/local/bin/claude \
    && codex --version && claude --version
ARG GH_VERSION=2.102.0
RUN cd /tmp \
    && curl -fsSLO "https://github.com/cli/cli/releases/download/v${GH_VERSION}/gh_${GH_VERSION}_linux_${TARGETARCH}.tar.gz" \
    && curl -fsSLo gh_checksums.txt "https://github.com/cli/cli/releases/download/v${GH_VERSION}/gh_${GH_VERSION}_checksums.txt" \
    && grep "  gh_${GH_VERSION}_linux_${TARGETARCH}.tar.gz$" gh_checksums.txt | sha256sum --check \
    && tar -xzf "gh_${GH_VERSION}_linux_${TARGETARCH}.tar.gz" \
    && install -m 0755 "gh_${GH_VERSION}_linux_${TARGETARCH}/bin/gh" /usr/local/bin/gh \
    && rm -rf gh_*
COPY --from=target-toolchain /usr/local/go /usr/local/go
RUN test "$(/usr/local/go/bin/go env GOHOSTARCH)" = "${TARGETARCH}" \
    && ln -s /usr/local/go/bin/go /usr/local/bin/go \
    && ln -s /usr/local/go/bin/gofmt /usr/local/bin/gofmt
RUN command -v ps >/dev/null && ps axeww -o pid=,command= >/dev/null
COPY --from=build /jidoka /usr/local/bin/jidoka
ENV PATH="/usr/local/go/bin:${PATH}" HOME=/home/agent CODEX_HOME=/home/agent/.codex GIT_TERMINAL_PROMPT=0
USER 1000:1000
RUN /bin/bash -lc 'test "$(command -v go)" = /usr/local/bin/go && command -v gofmt >/dev/null && go version'
WORKDIR /source
ENTRYPOINT ["jidoka"]
CMD ["inside", "run"]

# The runner image with Chromium for Playwright and its system libraries,
# ghcr.io/leonberner/jidoka-runner-browser: what a runner labeled browser runs
# frontend jobs in. Build it with --target runner-browser. PLAYWRIGHT_VERSION is
# the @playwright/test version in internal/controlplane/web/package.json, whose
# browsers a step's Playwright looks for in PLAYWRIGHT_BROWSERS_PATH.
FROM runner AS runner-browser
ARG PLAYWRIGHT_VERSION=1.65.2
ENV PLAYWRIGHT_BROWSERS_PATH=/ms-playwright
USER root
RUN HOME=/root npx --yes "playwright@${PLAYWRIGHT_VERSION}" install --with-deps chromium \
    && rm -rf /root/.npm /tmp/* /var/lib/apt/lists/*
USER 1000:1000

# Jidoka in one container, ghcr.io/leonberner/jidoka: the control plane runs as
# jidoka (UID 7331) and owns /data, and a local runner runs as root and starts
# the steps of each run as a step user of its own. The entrypoint creates them
# at start, one for each slot: jidoka-step-1 (UID 2001) to jidoka-step-N. The
# runner image's node user (UID 1000) and its /source are removed, so no other
# account is left for a step. No program in it is setuid, so a step has no way
# back to another user. See docs/docker.md.
FROM runner
USER root
RUN apt-get update && apt-get install -y --no-install-recommends tini bubblewrap && rm -rf /var/lib/apt/lists/* \
    && groupadd --gid 7331 jidoka \
    && useradd --uid 7331 --gid 7331 --home-dir /data --no-create-home --shell /usr/sbin/nologin jidoka \
    && userdel --remove node \
    && rmdir /source \
    && install -d -o jidoka -g jidoka -m 0700 /data \
    && find / -xdev -type f -perm /6000 -exec chmod a-s {} +
COPY deploy/docker/entrypoint.sh /usr/local/lib/jidoka/entrypoint.sh
COPY deploy/docker/jidoka /usr/local/sbin/jidoka
ENV HOME=/root
WORKDIR /data
VOLUME /data
EXPOSE 7331
ENTRYPOINT ["/usr/bin/tini", "--", "/usr/local/lib/jidoka/entrypoint.sh"]
CMD []
