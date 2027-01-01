#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
#
# Proves that the build image can run Sharkfin's checks. Run it from a checkout, in the image, with
# the environment that a Nexus pool job gets:
#
#   env -i PATH="$PATH" HOME="$HOME" LANG="$LANG" ci/build-image/smoke.sh
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."

step() { printf '\n=== %s (%ss)\n' "$*" "$SECONDS"; }

[[ "$(id -u)" != 0 ]] || { echo "the image must not run as root" >&2; exit 1; }

step "tools and caches without the image's ENV"
for name in MISE_DATA_DIR MISE_TRUSTED_CONFIG_PATHS MISE_YES GOMODCACHE pnpm_config_store_dir PLAYWRIGHT_BROWSERS_PATH; do
  [[ -z "${!name+set}" ]] || { echo "$name is set; run this with env -i, see above" >&2; exit 1; }
done
expect() { [[ "$2" == "$3" ]] || { echo "$1 is '$2', not '$3'" >&2; exit 1; }; }
expect "missing mise tools" "$(mise ls --current --missing --no-header)" ""
expect "GOMODCACHE" "$(go env GOMODCACHE)" /opt/go/mod
expect "pnpm store" "$(dirname "$(pnpm store path)")" /opt/pnpm-store
expect "Playwright browsers" "$(readlink -f ~/.cache/ms-playwright)" /opt/ms-playwright
# Without a proxy, this fails for any module that is not in the image.
for module in . client/go tests/e2e; do (cd "$module" && GOPROXY=off go mod download); done

step "mise run lint"
mise run lint

step "policy tests"
go test ./pkg/policy/...

step "e2e on PostgreSQL"
SHARKFIN_DB="$(sharkfin-build-pg)"
export SHARKFIN_DB
trap 'sharkfin-build-pg stop' EXIT
version="$(psql "$SHARKFIN_DB" -Atc 'SHOW server_version')"
echo "PostgreSQL $version"
[[ "$version" == 19.* ]]
# In three parts like CI, because each go test run has a time limit of its own.
for shard in 1 2 3; do
  step "e2e on PostgreSQL, part $shard of 3"
  E2E_SHARD=$shard E2E_SHARDS=3 mise run e2e
done
unset SHARKFIN_DB

step "browser spec in Chromium and WebKit"
pnpm install --frozen-lockfile --offline
pnpm --filter @workfort/sharkfin-client build
# This spec is not in webkitIgnore (playwright.config.ts), so both projects run it.
for browser in chromium webkit; do
  CI=true pnpm --filter @workfort/sharkfin-ui test:e2e --project="$browser" no-tts.spec.ts
done

step "all smoke checks passed"
