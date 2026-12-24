#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
#
# Proves that the build image can run Sharkfin's checks. Run it from a checkout, in the image.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."

step() { printf '\n=== %s (%ss)\n' "$*" "$SECONDS"; }

[[ "$(id -u)" != 0 ]] || { echo "the image must not run as root" >&2; exit 1; }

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
[[ "$version" == 17.* ]]
# In three parts like CI, because each go test run has a time limit of its own.
for shard in 1 2 3; do
  step "e2e on PostgreSQL, part $shard of 3"
  E2E_SHARD=$shard E2E_SHARDS=3 mise run e2e
done
unset SHARKFIN_DB

step "browser spec in Chromium and WebKit"
pnpm install --frozen-lockfile --prefer-offline
pnpm --filter @workfort/sharkfin-client build
# This spec is not in webkitIgnore (playwright.config.ts), so both projects run it.
for browser in chromium webkit; do
  CI=true pnpm --filter @workfort/sharkfin-ui test:e2e --project "$browser" no-tts.spec.ts
done

step "all smoke checks passed"
