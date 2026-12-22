#!/bin/sh
set -eu

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

REPO="${UPSTREAM_REPO:-https://github.com/cloudflare/cloudflared}"
GITHUB_REPO="${UPSTREAM_GITHUB_REPO:-cloudflare/cloudflared}"
REQUESTED_VERSION="${1:-${UPSTREAM_VERSION:-}}"
LOCK_TAG="$(awk -F': *' '/^upstream_tag:/{print $2}' upstream.lock)"
LOCK_COMMIT="$(awk -F': *' '/^upstream_commit:/{print $2}' upstream.lock)"

if [ -n "$REQUESTED_VERSION" ]; then
	if ! printf '%s\n' "$REQUESTED_VERSION" | grep -Eq '^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$'; then
		echo "error: invalid requested upstream version: $REQUESTED_VERSION (want exact stable x.y.z)" >&2
		exit 1
	fi
fi

# Publication state is a separate piece of evidence from Git tags: only an
# official GitHub Release with draft=false, prerelease=false and a published_at
# timestamp counts. --paginate ensures a stable release cannot be missed on a
# later page; --jq emits one TSV row per release from every page.
if ! RELEASES="$(gh api --paginate --jq '.[] | [(.tag_name // ""), (.draft | tostring), (.prerelease | tostring), (.published_at // "")] | @tsv' "repos/${GITHUB_REPO}/releases?per_page=100" 2>/dev/null)"; then
	echo "error: failed to query GitHub Releases for $GITHUB_REPO" >&2
	exit 1
fi
if ! printf '%s\n' "$RELEASES" | awk -F'\t' '
	NF == 0 { next }
	NF != 4 || ($2 != "true" && $2 != "false") || ($3 != "true" && $3 != "false") { exit 1 }
'; then
	echo "error: malformed GitHub Releases response for $GITHUB_REPO" >&2
	exit 1
fi

# Latest officially published stable x.y.z Release. Draft, prerelease and
# releases without a publication timestamp are never selected; tag names alone
# are not proof of a published release. No fallback to older versions on error.
TAG="$(printf '%s\n' "$RELEASES" | awk -F'\t' '
	$1 ~ /^[0-9]+\.[0-9]+\.[0-9]+$/ &&
	$2 == "false" &&
	$3 == "false" &&
	$4 != "" && $4 != "null" { print $1 }
' | sort -V | tail -n1)"
if [ -z "$TAG" ]; then
	echo "error: no published stable GitHub Release found for $GITHUB_REPO" >&2
	exit 1
fi

# An explicit version is only accepted as an assertion of the latest published
# stable release; selecting an older but still published version is forbidden.
if [ -n "$REQUESTED_VERSION" ] && [ "$REQUESTED_VERSION" != "$TAG" ]; then
	echo "error: requested upstream version $REQUESTED_VERSION is not the latest published stable release $TAG" >&2
	exit 1
fi

# Single Git query so the selected release tag and its source commit come from a
# consistent repository state. Do NOT pass --refs: that suppresses the peeled
# "^{}" lines we need to resolve annotated tags to their commit object.
if ! RAW="$(git ls-remote --tags "$REPO")"; then
	echo "error: failed to query upstream tags from $REPO" >&2
	exit 1
fi

# Annotated tag -> peeled commit ("refs/tags/TAG^{}"); lightweight tag -> the
# commit the tag ref points at ("refs/tags/TAG"). Never fall back to another tag.
COMMIT="$(printf '%s\n' "$RAW" | awk -v t="refs/tags/${TAG}^{}" '$2==t{print $1; exit}')"
if [ -z "$COMMIT" ]; then
	COMMIT="$(printf '%s\n' "$RAW" | awk -v t="refs/tags/${TAG}" '$2==t{print $1; exit}')"
fi
if [ -z "$COMMIT" ]; then
	echo "error: cannot resolve commit for tag $TAG" >&2
	exit 1
fi
case "$COMMIT" in
	*[!0-9a-f]*)
		echo "error: invalid commit for tag $TAG: $COMMIT" >&2
		exit 1
		;;
esac
if [ "${#COMMIT}" -ne 40 ] && [ "${#COMMIT}" -ne 64 ]; then
	echo "error: invalid commit for tag $TAG: $COMMIT" >&2
	exit 1
fi

# Informational only: whether the detected tag/commit differs from upstream.lock.
# A mismatch does NOT fail the run; the lock is a maintenance baseline, not a gate
# and never selects the build version.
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
