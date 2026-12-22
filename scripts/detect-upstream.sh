#!/bin/sh
set -eu

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

REPO="${UPSTREAM_REPO:-https://github.com/cloudflare/cloudflared}"
REQUESTED_VERSION="${1:-${UPSTREAM_VERSION:-}}"
LOCK_TAG="$(awk -F': *' '/^upstream_tag:/{print $2}' upstream.lock)"
LOCK_COMMIT="$(awk -F': *' '/^upstream_commit:/{print $2}' upstream.lock)"

# Single query so the tag name and its commit come from a consistent snapshot.
# Do NOT pass --refs: that suppresses the peeled "^{}" lines we need to resolve
# annotated tags to their commit object.
if ! RAW="$(git ls-remote --tags "$REPO")"; then
	echo "error: failed to query upstream tags from $REPO" >&2
	exit 1
fi

# Latest stable release tag. The x.y.z regex inherently excludes prereleases
# (e.g. x.y.z-rc1) and the peeled "refs/tags/x.y.z^{}" lines.
# An explicit version input must be an exact official stable x.y.z tag that
# exists in the upstream repository; RC/preview/dev and missing tags fail closed.
if [ -n "$REQUESTED_VERSION" ]; then
	if ! printf '%s\n' "$REQUESTED_VERSION" | grep -Eq '^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$'; then
		echo "error: invalid requested upstream version: $REQUESTED_VERSION (want exact stable x.y.z)" >&2
		exit 1
	fi
	if ! printf '%s\n' "$RAW" \
		| awk '{print $2}' \
		| grep -Fxq "refs/tags/${REQUESTED_VERSION}"; then
		echo "error: requested stable upstream tag $REQUESTED_VERSION not found in $REPO" >&2
		exit 1
	fi
	TAG="$REQUESTED_VERSION"
else
	TAG="$(printf '%s\n' "$RAW" \
		| awk '{print $2}' \
		| grep -E '^refs/tags/[0-9]+\.[0-9]+\.[0-9]+$' \
		| sed 's#^refs/tags/##' \
		| sort -V | tail -n1)"
	if [ -z "$TAG" ]; then
		echo "error: no stable upstream tag found in $REPO" >&2
		exit 1
	fi
fi

# Annotated tag -> peeled commit ("refs/tags/TAG^{}"); lightweight tag -> the
# commit the tag ref points at ("refs/tags/TAG"). Never fall back to a random tag.
COMMIT="$(printf '%s\n' "$RAW" | awk -v t="refs/tags/${TAG}^{}" '$2==t{print $1; exit}')"
if [ -z "$COMMIT" ]; then
	COMMIT="$(printf '%s\n' "$RAW" | awk -v t="refs/tags/${TAG}" '$2==t{print $1; exit}')"
fi
if [ -z "$COMMIT" ]; then
	echo "error: cannot resolve commit for tag $TAG" >&2
	exit 1
fi

# Informational only: whether the detected tag/commit differs from upstream.lock.
# A mismatch does NOT fail the run; the lock is a maintenance baseline, not a gate.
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
