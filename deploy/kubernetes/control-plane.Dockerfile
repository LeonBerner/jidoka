FROM --platform=$BUILDPLATFORM node:22.24.0-bookworm-slim@sha256:c88745c2d38bc82ba20d2bdfdb18423b1d2b8968dbcfc6dbae140044ed14b31e AS web
WORKDIR /web
COPY web/package.json web/package-lock.json ./
RUN npm ci --ignore-scripts --no-audit --no-fund
COPY web ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.27.5-bookworm@sha256:d545147393d9f53226bb60624f0f53a6173493c9d3eb456ec800e15b9152036e AS build
ARG TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /web/dist web/dist
ARG VERSION=development
RUN CGO_ENABLED=0 GOOS=linux GOARCH=${TARGETARCH} go build -tags webapp -trimpath -ldflags="-X main.version=${VERSION}" -o /tsune ./cmd/tsune

FROM debian:bookworm-slim@sha256:8fc23199a66929a35c183c2592c022cd5a99f07fd512fc0e1b9cee4b7329fe2c
ARG TARGETARCH
ARG KUBECTL_VERSION=v1.36.4
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates curl git python3 procps \
    && rm -rf /var/lib/apt/lists/* \
    && curl -fsSLo /usr/local/bin/kubectl "https://dl.k8s.io/release/${KUBECTL_VERSION}/bin/linux/${TARGETARCH}/kubectl" \
    && curl -fsSLo /tmp/kubectl.sha256 "https://dl.k8s.io/release/${KUBECTL_VERSION}/bin/linux/${TARGETARCH}/kubectl.sha256" \
    && echo "$(cat /tmp/kubectl.sha256)  /usr/local/bin/kubectl" | sha256sum --check \
    && chmod 0755 /usr/local/bin/kubectl && rm /tmp/kubectl.sha256
ARG GH_VERSION=2.102.0
RUN cd /tmp \
    && curl -fsSLO "https://github.com/cli/cli/releases/download/v${GH_VERSION}/gh_${GH_VERSION}_linux_${TARGETARCH}.tar.gz" \
    && curl -fsSLo gh_checksums.txt "https://github.com/cli/cli/releases/download/v${GH_VERSION}/gh_${GH_VERSION}_checksums.txt" \
    && grep "  gh_${GH_VERSION}_linux_${TARGETARCH}.tar.gz$" gh_checksums.txt | sha256sum --check \
    && tar -xzf "gh_${GH_VERSION}_linux_${TARGETARCH}.tar.gz" \
    && install -m 0755 "gh_${GH_VERSION}_linux_${TARGETARCH}/bin/gh" /usr/local/bin/gh \
    && gh api --help | grep -q -- --slurp \
    && rm -rf gh_*
RUN command -v ps >/dev/null && ps axeww -o pid=,command= >/dev/null
COPY --from=build /tsune /usr/local/bin/tsune
ENV HOME=/var/lib/tsune/home GIT_TERMINAL_PROMPT=0
USER 1000:1000
WORKDIR /var/lib/tsune
ENTRYPOINT ["tsune"]
CMD ["start", "--config=/var/lib/tsune/config.yaml"]
