#!/bin/sh
set -eu

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

TAG="${1:-${UPSTREAM_TAG:-}}"
[ -n "$TAG" ] || { echo "error: no upstream tag" >&2; exit 2; }

# Reject traversal, path separators and unsupported tag characters before any
# destructive work on $DEST.
case "$TAG" in
	'' | [!A-Za-z0-9]* | *[!A-Za-z0-9._+-]* | *..*)
	echo "error: invalid upstream tag: $TAG" >&2
	exit 2
	;;
esac
if [ "${#TAG}" -gt 64 ]; then
	echo "error: invalid upstream tag: $TAG" >&2
	exit 2
fi

# The expected upstream commit is the authoritative identity for this build.
# A build snapshot always requires an explicit commit; upstream.lock is a
# maintenance baseline and never selects or validates the build version.
EXPECTED_COMMIT="${EXPECTED_UPSTREAM_COMMIT:-}"
if [ -z "$EXPECTED_COMMIT" ]; then
	echo "error: EXPECTED_UPSTREAM_COMMIT is required" >&2
	exit 1
fi
case "$EXPECTED_COMMIT" in
	*[!0-9a-f]*)
	echo "error: invalid EXPECTED_UPSTREAM_COMMIT: $EXPECTED_COMMIT" >&2
	exit 1
	;;
esac
if [ "${#EXPECTED_COMMIT}" -ne 40 ] && [ "${#EXPECTED_COMMIT}" -ne 64 ]; then
	echo "error: invalid EXPECTED_UPSTREAM_COMMIT: $EXPECTED_COMMIT" >&2
	exit 1
fi

DEST="$ROOT/.build/$TAG"
BUILD_ROOT="$ROOT/.build"
case "$DEST" in
	"$BUILD_ROOT"/*) ;;
	*)
	echo "error: refusing destination outside $BUILD_ROOT: $DEST" >&2
	exit 2
	;;
esac
if [ -L "$BUILD_ROOT" ]; then
	echo "error: refusing symlinked build root: $BUILD_ROOT" >&2
	exit 2
fi
if [ -e "$BUILD_ROOT" ] && [ ! -d "$BUILD_ROOT" ]; then
	echo "error: build root is not a directory: $BUILD_ROOT" >&2
	exit 2
fi
if [ -d "$BUILD_ROOT" ]; then
	REAL_ROOT="$(cd "$ROOT" && pwd -P)"
	REAL_BUILD="$(cd "$BUILD_ROOT" && pwd -P)"
	if [ "$REAL_BUILD" != "$REAL_ROOT/.build" ]; then
		echo "error: build root resolves outside expected path: $REAL_BUILD" >&2
		exit 2
	fi
fi
if [ -L "$DEST" ]; then
	echo "error: refusing symlinked destination: $DEST" >&2
	exit 2
fi
UPSTREAM_LOCAL="${UPSTREAM_LOCAL:-$ROOT/upstream-cloudflared}"
UPSTREAM_REPO="${UPSTREAM_REPO:-https://github.com/cloudflare/cloudflared}"
SERIES="$ROOT/patches/series"

if [ ! -f "$SERIES" ]; then
	echo "error: missing $SERIES" >&2
	exit 1
fi

# Parse and validate the authoritative patch series before touching the tree.
# The same validation rules are enforced by scripts/buildmanifest.
SEEN="|"
COUNT=0
SERIES_LINES="$(mktemp)"
trap 'rm -f "$SERIES_LINES"' EXIT INT TERM
while IFS= read -r raw || [ -n "$raw" ]; do
	line="$(printf '%s' "$raw" | tr -d '\r')"
	line="$(printf '%s' "$line" | sed 's/^[[:space:]]*//; s/[[:space:]]*$//')"
	case "$line" in
	'' | \#*) continue ;;
	esac
	case "$line" in
	*[[:space:]]* | */* | *\\* | *'*'* | *'?'* | *'['* | *']'* | *'{'* | *'}'* | *'..'* | -*)
		echo "error: invalid patches/series entry: $line" >&2
		exit 1
		;;
	esac
	case "$line" in
	*.patch) ;;
	*)
		echo "error: patches/series entry must end in .patch: $line" >&2
		exit 1
		;;
	esac
	case "$SEEN" in
	*"|$line|"*)
		echo "error: duplicate patches/series entry: $line" >&2
		exit 1
		;;
	esac
	if [ ! -f "$ROOT/patches/$line" ]; then
		echo "error: patch listed in patches/series is missing: $line" >&2
		exit 1
	fi
	SEEN="$SEEN$line|"
	COUNT=$((COUNT + 1))
	printf '%s\n' "$line" >> "$SERIES_LINES"
done < "$SERIES"
if [ "$COUNT" -eq 0 ]; then
	echo "error: patches/series is empty" >&2
	exit 1
fi

# Every .patch under patches/ must be listed in the series.
UNLISTED="$(find "$ROOT/patches" -type f -name '*.patch' | while IFS= read -r p; do
	rel="${p#"$ROOT/patches/"}"
	case "$SEEN" in
	*"|$rel|"*) ;;
	*) printf '%s\n' "$rel" ;;
	esac
done)"
if [ -n "$UNLISTED" ]; then
	echo "error: patch not listed in patches/series: $UNLISTED" >&2
	exit 1
fi

if [ -d "$UPSTREAM_LOCAL/.git" ] && git -C "$UPSTREAM_LOCAL" show-ref --verify --quiet "refs/tags/$TAG"; then
	# Never trust a residual local tag by name: it must resolve to the exact
	# expected commit and be a commit object before any worktree is created.
	LOCAL_COMMIT="$(git -C "$UPSTREAM_LOCAL" rev-parse --verify --quiet "refs/tags/${TAG}^{commit}" || true)"
	if [ -z "$LOCAL_COMMIT" ]; then
		echo "error: local upstream tag $TAG cannot be resolved to a commit" >&2
		exit 1
	fi
	if [ "$LOCAL_COMMIT" != "$EXPECTED_COMMIT" ]; then
		echo "error: local upstream tag $TAG resolves to $LOCAL_COMMIT, want $EXPECTED_COMMIT" >&2
		exit 1
	fi
	if [ -e "$DEST" ]; then
		git -C "$UPSTREAM_LOCAL" worktree remove --force "$DEST" >/dev/null 2>&1 || rm -rf "$DEST"
	fi
	mkdir -p "$ROOT/.build"
	git -C "$UPSTREAM_LOCAL" worktree add --detach "$DEST" "$LOCAL_COMMIT" >/dev/null
else
	rm -rf "$DEST"
	mkdir -p "$ROOT/.build"
	git clone --depth 1 --branch "$TAG" "$UPSTREAM_REPO" "$DEST"
fi

REV="$(git -C "$DEST" rev-parse HEAD)"
# Confirm HEAD really is a commit object and matches the expected SHA for both
# the local worktree and the remote clone paths.
KIND="$(git -C "$DEST" cat-file -t "$REV" 2>/dev/null || true)"
if [ "$KIND" != "commit" ]; then
	echo "error: assembled HEAD $REV is not a commit object ($KIND)" >&2
	exit 1
fi
if [ "$REV" != "$EXPECTED_COMMIT" ]; then
	echo "error: commit mismatch for $TAG: got $REV want $EXPECTED_COMMIT" >&2
	exit 1
fi

rm -rf "$DEST/cache"
cp -a "$ROOT/cache" "$DEST/cache"

while IFS= read -r name; do
	echo "applying $name"
	git -C "$DEST" apply --3way "$ROOT/patches/$name"
done < "$SERIES_LINES"

echo "assembled $TAG at $DEST (commit $REV)"
