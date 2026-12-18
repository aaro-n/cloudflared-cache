#!/bin/sh
set -eu

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

LOCK_TAG="$(awk -F': *' '/^upstream_tag:/{print $2}' upstream.lock)"
LOCK_COMMIT="$(awk -F': *' '/^upstream_commit:/{print $2}' upstream.lock)"
TAG="${1:-$LOCK_TAG}"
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
# CI sets REQUIRE_EXPECTED_UPSTREAM_COMMIT=1 so it can never silently fall back
# to the (moving) upstream.lock baseline.
EXPECTED_COMMIT="${EXPECTED_UPSTREAM_COMMIT:-}"
if [ "${REQUIRE_EXPECTED_UPSTREAM_COMMIT:-}" = "1" ] && [ -z "$EXPECTED_COMMIT" ]; then
	echo "error: REQUIRE_EXPECTED_UPSTREAM_COMMIT=1 but EXPECTED_UPSTREAM_COMMIT is empty" >&2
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
if [ -n "$EXPECTED_COMMIT" ]; then
	# Confirm HEAD really is a commit object and matches the expected SHA.
	KIND="$(git -C "$DEST" cat-file -t "$REV" 2>/dev/null || true)"
	if [ "$KIND" != "commit" ]; then
		echo "error: assembled HEAD $REV is not a commit object ($KIND)" >&2
		exit 1
	fi
	if [ "$REV" != "$EXPECTED_COMMIT" ]; then
		echo "error: commit mismatch for $TAG: got $REV want $EXPECTED_COMMIT" >&2
		exit 1
	fi
elif [ "$TAG" = "$LOCK_TAG" ] && [ -n "$LOCK_COMMIT" ] && [ "$REV" != "$LOCK_COMMIT" ]; then
	echo "error: commit mismatch for $TAG: got $REV want $LOCK_COMMIT" >&2
	exit 1
fi

rm -rf "$DEST/cache"
cp -a "$ROOT/cache" "$DEST/cache"

while IFS= read -r name; do
	echo "applying $name"
	git -C "$DEST" apply --3way "$ROOT/patches/$name"
done < "$SERIES_LINES"

echo "assembled $TAG at $DEST (commit $REV)"
