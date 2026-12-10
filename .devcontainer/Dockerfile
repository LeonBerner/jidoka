# The toolchain that builds and checks Jidoka. Each version matches .tool-versions, and
# scripts/test_toolchain.py fails when they differ.

FROM node:22.22.2-bookworm-slim@sha256:9f6d5975c7dca860947d3915877f85607946403fc55349f39b4bc3688448bb6e AS node

# Bookworm's Git 2.39 predates hooks set in config, which the runner's workspace tests plant.
FROM golang:1.26.11-bookworm@sha256:ea47ee45f1284d60f9cc09cb2c3bb4f508c256b640bd8bb30342ff13d1adcb52 AS git
ARG GIT_VERSION=2.56.1
SHELL ["/bin/bash", "-o", "pipefail", "-c"]
RUN apt-get update \
    && apt-get install -y --no-install-recommends libcurl4-gnutls-dev libexpat1-dev xz-utils zlib1g-dev \
    && rm -rf /var/lib/apt/lists/* \
    && cd /tmp \
    && curl -fsSLO "https://mirrors.edge.kernel.org/pub/software/scm/git/git-${GIT_VERSION}.tar.xz" \
    && curl -fsSLo git_checksums.txt "https://mirrors.edge.kernel.org/pub/software/scm/git/sha256sums.asc" \
    && grep "  git-${GIT_VERSION}.tar.xz$" git_checksums.txt | sha256sum --check \
    && tar -xJf "git-${GIT_VERSION}.tar.xz" \
    && make -C "git-${GIT_VERSION}" -j"$(nproc)" prefix=/usr/local NO_OPENSSL=1 NO_RUST=1 NO_TCLTK=1 NO_GETTEXT=1 NO_PYTHON=1 DESTDIR=/out install

FROM golang:1.26.11-bookworm@sha256:ea47ee45f1284d60f9cc09cb2c3bb4f508c256b640bd8bb30342ff13d1adcb52
ARG TARGETARCH
SHELL ["/bin/bash", "-o", "pipefail", "-c"]

COPY --from=git /out/usr/local /usr/local
RUN test "$(command -v git)" = /usr/local/bin/git && git --version

RUN apt-get update \
    && apt-get install -y --no-install-recommends python3 sudo \
    && rm -rf /var/lib/apt/lists/*

COPY --from=node /usr/local/bin/node /usr/local/bin/node
COPY --from=node /usr/local/lib/node_modules /usr/local/lib/node_modules
RUN ln -s ../lib/node_modules/npm/bin/npm-cli.js /usr/local/bin/npm \
    && ln -s ../lib/node_modules/npm/bin/npx-cli.js /usr/local/bin/npx \
    && node --version && npm --version

ARG JUST_VERSION=1.59.0
RUN case "${TARGETARCH}" in amd64) arch=x86_64 ;; arm64) arch=aarch64 ;; *) echo "no just build for ${TARGETARCH}" >&2; exit 1 ;; esac \
    && archive="just-${JUST_VERSION}-${arch}-unknown-linux-musl.tar.gz" \
    && cd /tmp \
    && curl -fsSLO "https://github.com/casey/just/releases/download/${JUST_VERSION}/${archive}" \
    && curl -fsSLo just_checksums.txt "https://github.com/casey/just/releases/download/${JUST_VERSION}/SHA256SUMS" \
    && grep "  ${archive}$" just_checksums.txt | sha256sum --check \
    && tar -xzf "${archive}" just \
    && install -m 0755 just /usr/local/bin/just \
    && rm -f just "${archive}" just_checksums.txt

ARG GH_VERSION=2.102.0
RUN cd /tmp \
    && curl -fsSLO "https://github.com/cli/cli/releases/download/v${GH_VERSION}/gh_${GH_VERSION}_linux_${TARGETARCH}.tar.gz" \
    && curl -fsSLo gh_checksums.txt "https://github.com/cli/cli/releases/download/v${GH_VERSION}/gh_${GH_VERSION}_checksums.txt" \
    && grep "  gh_${GH_VERSION}_linux_${TARGETARCH}.tar.gz$" gh_checksums.txt | sha256sum --check \
    && tar -xzf "gh_${GH_VERSION}_linux_${TARGETARCH}.tar.gz" \
    && install -m 0755 "gh_${GH_VERSION}_linux_${TARGETARCH}/bin/gh" /usr/local/bin/gh \
    && rm -rf gh_*

# The dev container CLI gives this user your UID and GID, so files it writes to the
# checkout stay yours. sudo lets postCreateCommand hand it the cache volumes, which
# Docker creates as root.
RUN groupadd --gid 1000 dev \
    && useradd --uid 1000 --gid 1000 --create-home --shell /bin/bash dev \
    && echo 'dev ALL=(root) NOPASSWD:ALL' > /etc/sudoers.d/dev \
    && chmod 0440 /etc/sudoers.d/dev

# GOTOOLCHAIN=local: a go.mod that asks for a newer Go fails instead of downloading it.
ENV GOTOOLCHAIN=local \
    GOPATH=/home/dev/go \
    GOCACHE=/home/dev/.cache/go-build \
    PATH=/home/dev/go/bin:${PATH}

USER dev
RUN mkdir -p /home/dev/go/pkg/mod /home/dev/.cache/go-build
