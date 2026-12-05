#!/bin/sh
set -eu

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

REPO="${UPSTREAM_REPO:-https://github.com/cloudflare/cloudflared}"
LOCK_TAG="$(awk -F': *' '/^upstream_tag:/{print $2}' upstream.lock)"
LOCK_COMMIT="$(awk -F': *' '/^upstream_commit:/{print $2}' upstream.lock)"

TAG="$(git ls-remote --tags --refs "$REPO" | awk -F'/' '{print $NF}' | grep -E '^[0-9]+\.[0-9]+\.[0-9]+$' | sort -V | tail -n1 || true)"
if [ -z "$TAG" ]; then
	TAG="$(git ls-remote --tags --refs "$REPO" | awk -F'/' '{print $NF}' | sort -V | tail -n1)"
fi
COMMIT="$(git ls-remote --tags "$REPO" "refs/tags/$TAG^{}" | awk '{print $1}')"
if [ -z "$COMMIT" ]; then
	COMMIT="$(git ls-remote --tags --refs "$REPO" "refs/tags/$TAG" | awk '{print $1}')"
fi
[ -n "$TAG" ] || { echo "error: no upstream tags found" >&2; exit 1; }

CHANGED=false
if [ "$TAG" != "$LOCK_TAG" ] || [ "$COMMIT" != "$LOCK_COMMIT" ]; then
	CHANGED=true
fi

echo "tag=$TAG"
echo "commit=$COMMIT"
echo "changed=$CHANGED"

if [ -n "${GITHUB_OUTPUT:-}" ]; then
	{
		echo "tag=$TAG"
		echo "commit=$COMMIT"
		echo "changed=$CHANGED"
	} >> "$GITHUB_OUTPUT"
fi
