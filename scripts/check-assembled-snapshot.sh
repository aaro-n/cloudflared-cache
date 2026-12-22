#!/bin/sh
# Verify that .build/<tag> is a complete assembled snapshot, not just an
# upstream clone with the right HEAD: exact expected upstream commit, project
# cache/ content and layout identical, and the full patch series from
# patches/series applicable in reverse order. The reverse chain runs on a
# private temporary copy (with its index/worktree state); the real tree is
# never modified.
set -eu

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

TAG="${1:-}"
[ -n "$TAG" ] || { echo "error: missing upstream tag argument" >&2; exit 2; }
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
if [ -L "$DEST" ] || [ ! -d "$DEST" ]; then
	echo "error: assembled snapshot $DEST is missing or not a directory" >&2
	exit 2
fi

GOT="$(git -C "$DEST" rev-parse HEAD 2>/dev/null || true)"
if [ "$(git -C "$DEST" cat-file -t "$GOT" 2>/dev/null || true)" != "commit" ]; then
	echo "error: assembled HEAD $GOT is not a commit object" >&2
	exit 1
fi
if [ "$GOT" != "$EXPECTED_COMMIT" ]; then
	echo "error: preassembled commit $GOT does not match expected $EXPECTED_COMMIT" >&2
	exit 1
fi

if [ ! -d "$ROOT/cache" ]; then
	echo "error: project cache/ directory is missing: $ROOT/cache" >&2
	exit 1
fi
if [ ! -d "$DEST/cache" ]; then
	echo "error: assembled cache/ directory is missing: $DEST/cache" >&2
	exit 1
fi
if ! diff -r "$ROOT/cache" "$DEST/cache" >/dev/null 2>&1; then
	echo "error: assembled cache/ content or layout differs from project cache/" >&2
	exit 1
fi

SERIES="$ROOT/patches/series"
if [ ! -f "$SERIES" ]; then
	echo "error: missing $SERIES" >&2
	exit 1
fi
SEEN="|"
COUNT=0
PATCHES=""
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
	PATCHES="$PATCHES$line
"
done < "$SERIES"
if [ "$COUNT" -eq 0 ]; then
	echo "error: patches/series is empty" >&2
	exit 1
fi

REVERSED="$(printf '%s' "$PATCHES" | awk '{ a[NR] = $0 } END { for (i = NR; i >= 1; i--) print a[i] }')"

# Reverse-apply the whole series for real in a private copy. Each invocation
# checks and mutates the copy's index + worktree, so dependent patches (same
# file, later patch builds on earlier content) are verified as a chain.
SNAP_TMP="$(mktemp -d "${TMPDIR:-/tmp}/cfc-snapshot-check.XXXXXX")"
cleanup() { rm -rf "$SNAP_TMP"; }
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
COPY="$SNAP_TMP/tree"
cp -a "$DEST" "$COPY"
if [ -f "$COPY/.git" ]; then
	# Linked worktree: drop the pointer so the copy never uses the original
	# git dir/index. Rebuild a standalone repo with the same HEAD, index and
	# read-only object access.
	if [ -n "$(git -C "$DEST" rev-parse --shared-index-path 2>/dev/null || true)" ]; then
		echo "error: linked worktree uses a split index; refusing to copy index without sharedindex" >&2
		exit 1
	fi
	if [ "$(git -C "$DEST" config --bool --get core.sparseCheckout 2>/dev/null || true)" = "true" ] || [ "$(git -C "$DEST" config --bool --get index.sparse 2>/dev/null || true)" = "true" ]; then
		echo "error: linked worktree uses a sparse index/checkout; unsupported by snapshot check" >&2
		exit 1
	fi
	rm -f "$COPY/.git"
	git init -q "$COPY"
	git -C "$COPY" fetch -q --no-tags --update-shallow "$DEST" HEAD
	COPY_SHA="$(git -C "$COPY" rev-parse 'FETCH_HEAD^{commit}')"
	git -C "$COPY" symbolic-ref HEAD refs/heads/snapshot-check
	git -C "$COPY" update-ref refs/heads/snapshot-check "$COPY_SHA"
	SRC_INDEX="$(git -C "$DEST" rev-parse --git-path index)"
	cp "$SRC_INDEX" "$COPY/.git/index"
	SRC_OBJECTS="$(git -C "$DEST" rev-parse --git-path objects)"
	case "$SRC_OBJECTS" in
	/*) ;;
	*) SRC_OBJECTS="$DEST/$SRC_OBJECTS" ;;
	esac
	mkdir -p "$COPY/.git/objects/info"
	printf '%s\n' "$SRC_OBJECTS" > "$COPY/.git/objects/info/alternates"
fi
# The copy has new inodes/paths; refresh the copied index stat cache so
# `git apply --index` can compare index and worktree content reliably.
if ! git -C "$COPY" update-index --refresh >"$SNAP_TMP/refresh.err" 2>&1; then
	echo "error: temporary snapshot copy index cannot be refreshed:" >&2
	sed 's/^/  /' "$SNAP_TMP/refresh.err" >&2
	exit 1
fi

while IFS= read -r name; do
	[ -n "$name" ] || continue
	if ! git -C "$COPY" apply --reverse --index "$ROOT/patches/$name" >"$SNAP_TMP/apply.err" 2>&1; then
		echo "error: patch not applied in assembled snapshot (reverse apply failed at $name):" >&2
		sed 's/^/  /' "$SNAP_TMP/apply.err" >&2
		exit 1
	fi
done <<EOF
$REVERSED
EOF
if ! git -C "$COPY" diff --quiet HEAD -- .; then
	echo "error: assembled snapshot does not reverse to upstream HEAD with patch series" >&2
	exit 1
fi

echo "assembled snapshot OK ($TAG)"
