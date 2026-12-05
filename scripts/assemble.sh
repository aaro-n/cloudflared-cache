#!/bin/sh
set -eu

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

LOCK_TAG="$(awk -F': *' '/^upstream_tag:/{print $2}' upstream.lock)"
LOCK_COMMIT="$(awk -F': *' '/^upstream_commit:/{print $2}' upstream.lock)"
TAG="${1:-$LOCK_TAG}"
[ -n "$TAG" ] || { echo "error: no upstream tag" >&2; exit 2; }

DEST="$ROOT/.build/$TAG"
UPSTREAM_LOCAL="${UPSTREAM_LOCAL:-$ROOT/upstream-cloudflared}"
UPSTREAM_REPO="${UPSTREAM_REPO:-https://github.com/cloudflare/cloudflared}"

if [ -d "$UPSTREAM_LOCAL/.git" ] && git -C "$UPSTREAM_LOCAL" rev-parse --verify --quiet "refs/tags/$TAG" >/dev/null; then
	if [ -e "$DEST" ]; then
		git -C "$UPSTREAM_LOCAL" worktree remove --force "$DEST" >/dev/null 2>&1 || rm -rf "$DEST"
	fi
	mkdir -p "$ROOT/.build"
	git -C "$UPSTREAM_LOCAL" worktree add --detach "$DEST" "$TAG" >/dev/null
else
	rm -rf "$DEST"
	mkdir -p "$ROOT/.build"
	git clone --depth 1 --branch "$TAG" "$UPSTREAM_REPO" "$DEST"
fi

REV="$(git -C "$DEST" rev-parse HEAD)"
if [ "$TAG" = "$LOCK_TAG" ] && [ -n "$LOCK_COMMIT" ] && [ "$REV" != "$LOCK_COMMIT" ]; then
	echo "error: commit mismatch for $TAG: got $REV want $LOCK_COMMIT" >&2
	exit 1
fi

rm -rf "$DEST/cache"
cp -a "$ROOT/cache" "$DEST/cache"

for p in "$ROOT"/patches/*.patch; do
	[ -e "$p" ] || continue
	echo "applying $(basename "$p")"
	git -C "$DEST" apply --3way "$p"
done

echo "assembled $TAG at $DEST (commit $REV)"
