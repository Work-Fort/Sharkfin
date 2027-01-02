# syntax=docker/dockerfile:1
# SPDX-License-Identifier: Apache-2.0
#
# ghcr.io/work-fort/sharkfin-build: everything Sharkfin's checks need, for running them as
# container jobs. Build it from the repository root:
#
#   docker build -f ci/build-image/Dockerfile -t sharkfin-build .

FROM node:26-trixie-slim AS node

FROM ubuntu:26.04
LABEL org.opencontainers.image.source="https://github.com/Work-Fort/Sharkfin" \
      org.opencontainers.image.description="Build and test image for Sharkfin" \
      org.opencontainers.image.licenses="Apache-2.0"

SHELL ["/bin/bash", "-euo", "pipefail", "-c"]

# PostgreSQL 19 comes from the PostgreSQL project's own repository; Ubuntu 26.04 has 18.
# sharkfin-build-pg makes its own cluster, so the package must not create one.
RUN export DEBIAN_FRONTEND=noninteractive \
    && apt-get update \
    && apt-get install -y --no-install-recommends \
         build-essential ca-certificates curl git jq openssh-client postgresql-common procps unzip xz-utils \
    && /usr/share/postgresql-common/pgdg/apt.postgresql.org.sh -y \
    && echo 'create_main_cluster = false' >> /etc/postgresql-common/createcluster.conf \
    && apt-get install -y --no-install-recommends postgresql-19 \
    && rm -rf /var/lib/apt/lists/*

COPY --from=node /usr/local/bin/node /usr/local/bin/node
COPY --from=node /usr/local/lib/node_modules /usr/local/lib/node_modules
RUN ln -s ../lib/node_modules/npm/bin/npm-cli.js /usr/local/bin/npm \
    && ln -s ../lib/node_modules/npm/bin/npx-cli.js /usr/local/bin/npx \
    && npm install -g pnpm@12.31.0 \
    && npm cache clean --force

ARG MISE_VERSION=v2026.12.23
RUN curl -fsSL -o /usr/local/bin/mise \
      "https://github.com/jdx/mise/releases/download/${MISE_VERSION}/mise-${MISE_VERSION}-linux-x64" \
    && chmod 0755 /usr/local/bin/mise

# ubuntu:26.04 ships a user "ubuntu" with uid 1000; replace it.
RUN userdel --remove ubuntu 2>/dev/null || true; \
    useradd --create-home --uid 1000 --shell /bin/bash build \
    && install -d -o build -g build /workspace /opt/mise /opt/go /opt/pnpm-store /opt/ms-playwright

# A Nexus pool job passes on only PATH, HOME, LANG, TZ and the SSL paths of an image's ENV. So
# everything else here is only for "docker run"; the files written below set the same for jobs.
ENV LANG=C.UTF-8 \
    MISE_DATA_DIR=/opt/mise \
    MISE_TRUSTED_CONFIG_PATHS=/ \
    MISE_YES=1 \
    GOMODCACHE=/opt/go/mod \
    pnpm_config_store_dir=/opt/pnpm-store \
    PLAYWRIGHT_BROWSERS_PATH=/opt/ms-playwright \
    PATH=/opt/mise/shims:/usr/lib/postgresql/19/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin

# The browsers have to match the lockfile's Playwright. Installing their system libraries needs root.
COPY pnpm-lock.yaml /tmp/lock/
RUN version="$(sed -nE "s|^  '@playwright/test@([0-9.]+)':.*|\1|p" /tmp/lock/pnpm-lock.yaml | head -n 1)" \
    && [[ -n "$version" ]] \
    && npx --yes "playwright@$version" install --with-deps chromium webkit \
    && chown -R build:build /opt/ms-playwright \
    && rm -rf /tmp/lock /root/.npm /var/lib/apt/lists/*

COPY ci/build-image/sharkfin-build-pg /usr/local/bin/sharkfin-build-pg

# System-wide config too, so go and golangci-lint also work outside a checkout.
COPY mise.toml /etc/mise/config.toml
RUN printf '\n[settings]\nyes = true\ntrusted_config_paths = ["/"]\n' >> /etc/mise/config.toml

# Numeric, so that Nexus can give the job's files to this user.
USER 1000:1000
ENV HOME=/home/build
WORKDIR /workspace

# The same settings as in ENV above, for jobs that don't get them.
RUN mkdir -p ~/.local/share ~/.cache ~/.config/go ~/.config/pnpm \
    && ln -s /opt/mise ~/.local/share/mise \
    && ln -s /opt/ms-playwright ~/.cache/ms-playwright \
    && echo 'GOMODCACHE=/opt/go/mod' > ~/.config/go/env \
    && echo 'storeDir: /opt/pnpm-store' > ~/.config/pnpm/config.yaml

# The token only avoids GitHub's rate limit for anonymous downloads. It stays out of the image.
RUN --mount=type=secret,id=github_token,uid=1000 \
    if [[ -s /run/secrets/github_token ]]; then GITHUB_TOKEN="$(< /run/secrets/github_token)"; export GITHUB_TOKEN; fi; \
    mise install \
    && mise reshim \
    && go version \
    && golangci-lint version

# Warm Go module cache and pnpm store.
COPY --chown=build:build go.mod go.sum /tmp/warm/
COPY --chown=build:build client/go/go.mod client/go/go.sum /tmp/warm/client/go/
COPY --chown=build:build tests/e2e/go.mod tests/e2e/go.sum /tmp/warm/tests/e2e/
COPY --chown=build:build pnpm-lock.yaml pnpm-workspace.yaml /tmp/warm/
RUN for module in . client/go tests/e2e; do (cd "/tmp/warm/$module" && go mod download); done \
    && (cd /tmp/warm && pnpm fetch) \
    && rm -rf /tmp/warm

CMD ["bash"]
