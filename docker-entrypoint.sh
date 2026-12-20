#!/bin/sh
set -eu

mkdir -p \
  "${MISE_DATA_DIR:-/opt/tools/mise}/shims" \
  "${MISE_CACHE_DIR:-/opt/tools/cache/mise}" \
  "${MISE_STATE_DIR:-/opt/tools/state/mise}" \
  /opt/tools/bin \
  /data/home/.local/bin \
  /data/config/mise \
  /data/config/tsnet \
  /workspaces

if [ -n "${EXTRA_PATH:-}" ]; then
  export PATH="${EXTRA_PATH}:${PATH}"
fi

if [ -n "${GH_TOKEN:-}" ] && command -v gh >/dev/null 2>&1; then
  gh auth setup-git >/dev/null 2>&1 || true
fi

exec /usr/local/bin/agy-remote "$@"
