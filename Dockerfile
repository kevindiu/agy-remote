# syntax=docker/dockerfile:1.7

FROM --platform=$BUILDPLATFORM node:26-trixie-slim AS web-builder
WORKDIR /src/web
COPY web/package.json web/package-lock.json* ./
RUN if [ -f package-lock.json ]; then npm ci; else npm install; fi
COPY web/ ./
RUN npm run typecheck && npm run build

FROM --platform=$BUILDPLATFORM golang:1.27-trixie AS go-builder
ARG TARGETOS=linux
ARG TARGETARCH=arm64
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ ./cmd/
COPY internal/ ./internal/
COPY web/embed.go ./web/embed.go
COPY --from=web-builder /src/web/dist ./web/dist
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath -ldflags="-s -w" -o /out/agy-remote ./cmd/agy-remote

FROM debian:trixie-slim AS runtime
ARG TARGETARCH=arm64

RUN apt-get update && apt-get install -y --no-install-recommends \
      ca-certificates \
      curl \
      gh \
      git \
      jq \
      openssh-client \
      ripgrep \
      tar \
      unzip \
      xz-utils \
    && rm -rf /var/lib/apt/lists/*

# Install official Antigravity CLI (`agy`) binary
RUN curl -fsSL https://antigravity.google/cli/install.sh | bash \
    && if [ -f /root/.local/bin/agy ]; then mv /root/.local/bin/agy /usr/local/bin/agy; fi \
    && chmod 0755 /usr/local/bin/agy

# Install official `mise` binary (NO languages preinstalled; managed globally from UI into /opt/tools)
RUN curl -fsSL https://mise.run | MISE_INSTALL_PATH=/usr/local/bin/mise sh \
    && chmod 0755 /usr/local/bin/mise

# Non-root runtime user
RUN groupadd --gid 1000 agy \
    && useradd --uid 1000 --gid 1000 --create-home --home-dir /data/home --shell /bin/bash agy \
    && mkdir -p /data/home /data/config/mise /data/config/tsnet /opt/tools/mise/shims /opt/tools/cache /opt/tools/state /opt/tools/bin /workspaces \
    && chown -R agy:agy /data /opt/tools /workspaces

COPY --from=go-builder /out/agy-remote /usr/local/bin/agy-remote
COPY docker-entrypoint.sh /usr/local/bin/docker-entrypoint.sh
RUN chmod 0755 /usr/local/bin/agy-remote /usr/local/bin/docker-entrypoint.sh

USER 1000:1000

ENV HOME=/data/home \
    MISE_GLOBAL_CONFIG_FILE=/data/config/mise/config.toml \
    MISE_DATA_DIR=/opt/tools/mise \
    MISE_CACHE_DIR=/opt/tools/cache/mise \
    MISE_STATE_DIR=/opt/tools/state/mise \
    MISE_YES=1 \
    GOPATH=/opt/tools/cache/go \
    GOMODCACHE=/opt/tools/cache/gomod \
    GRADLE_USER_HOME=/opt/tools/cache/gradle \
    NPM_CONFIG_CACHE=/opt/tools/cache/npm \
    WORKSPACES_DIR=/workspaces \
    LISTEN_ADDR=:8087 \
    PATH="/opt/tools/mise/shims:/opt/tools/bin:/data/home/.local/bin:/usr/local/bin:/usr/bin:/bin"

EXPOSE 8087

HEALTHCHECK --interval=30s --timeout=5s --start-period=15s --retries=3 \
  CMD ["/usr/local/bin/agy-remote", "healthcheck"]

ENTRYPOINT ["/usr/local/bin/docker-entrypoint.sh"]
