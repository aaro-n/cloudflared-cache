#!/bin/sh
# Offline tests for resolve-project-release.sh: picks the latest formally
# published project Release (draft/prerelease excluded) and resolves its tag
# commit (lightweight or annotated), failing closed on API/format errors.
set -eu
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"
TMP="$(mktemp -d "${TMPDIR:-/tmp}/cfc-resolve-release.XXXXXX")"
cleanup() { rm -rf "$TMP"; }
trap cleanup EXIT INT TERM

fail=0
ok() { printf 'ok - %s\n' "$1"; }
bad() { printf 'not ok - %s\n' "$1" >&2; fail=1; }

mkdir -p "$TMP/bin"
cat > "$TMP/bin/gh" <<'FAKE_GH'
#!/bin/sh
printf 'gh %s\n' "$*" >> "${FAKE_GH_LOG:-/dev/null}"
[ "${1:-}" = "api" ] || exit 1
shift
if [ "${1:-}" = "--paginate" ]; then
	[ "${2:-}" = "--jq" ] || exit 1
	query="$3"
	url="$4"
	case "$url" in
		*/releases\?per_page=100)
			[ "${FAKE_GH_RELEASES_RC:-0}" = 0 ] || exit "$FAKE_GH_RELEASES_RC"
			jq -r "$query" "${FAKE_GH_RELEASES_FILE:?}"
			;;
		*) exit 1 ;;
	esac
	exit $?
fi
url="$1"
case "$url" in
	*/git/ref/tags/*)
		[ "${FAKE_GH_REF_RC:-0}" = 0 ] || exit "$FAKE_GH_REF_RC"
		cat "${FAKE_GH_REF_FILE:?}"
		;;
	*/git/tags/*)
		[ "${FAKE_GH_TAG_RC:-0}" = 0 ] || exit "$FAKE_GH_TAG_RC"
		cat "${FAKE_GH_TAG_FILE:?}"
		;;
	*) exit 1 ;;
esac
FAKE_GH
chmod +x "$TMP/bin/gh"

COMMIT_A="$(printf '%040s' '' | tr ' ' a)"
COMMIT_B="$(printf '%040s' '' | tr ' ' b)"
COMMIT_C="$(printf '%040s' '' | tr ' ' c)"

printf '[]\n' > "$TMP/releases-empty.json"
cat > "$TMP/releases-mixed.json" <<'JSON'
[
  {"draft": true, "prerelease": false, "published_at": "2027-01-01T00:00:00Z", "tag_name": "v9.9.9"},
  {"draft": false, "prerelease": true, "published_at": "2027-01-02T00:00:00Z", "tag_name": "v0.3.0-rc.1"},
  {"draft": false, "prerelease": false, "published_at": "2026-12-01T00:00:00Z", "tag_name": "v0.1.0"},
  {"draft": false, "prerelease": false, "published_at": "2026-12-10T00:00:00Z", "tag_name": "v0.2.0"},
  {"draft": false, "prerelease": false, "published_at": "2026-12-05T00:00:00Z", "tag_name": "v0.1.5"}
]
JSON
cat > "$TMP/releases-only-unpublished.json" <<'JSON'
[
  {"draft": true, "prerelease": false, "published_at": null, "tag_name": "v0.2.0"},
  {"draft": false, "prerelease": true, "published_at": "2026-12-10T00:00:00Z", "tag_name": "v0.3.0-rc.1"}
]
JSON
cat > "$TMP/releases-bad-tag.json" <<'JSON'
[
  {"draft": false, "prerelease": false, "published_at": "2026-12-10T00:00:00Z", "tag_name": "release-1"}
]
JSON
cat > "$TMP/releases-bad-date.json" <<'JSON'
[
  {"draft": false, "prerelease": false, "published_at": "yesterday", "tag_name": "v0.2.0"}
]
JSON
cat > "$TMP/releases-null-tag.json" <<'JSON'
[
  {"draft": false, "prerelease": false, "published_at": "2026-12-10T00:00:00Z", "tag_name": null}
]
JSON
printf '{"message":"not an array"}\n' > "$TMP/releases-not-array.json"
printf '{broken\n' > "$TMP/releases-broken.json"

printf '{"object":{"type":"commit","sha":"%s"}}\n' "$COMMIT_A" > "$TMP/ref-lightweight.json"
printf '{"object":{"type":"tag","sha":"%s"}}\n' "$COMMIT_B" > "$TMP/ref-annotated.json"
printf '{"object":{"type":"commit","sha":"%s"}}\n' "$COMMIT_C" > "$TMP/tag-object.json"
printf '{"object":{"type":"blob","sha":"%s"}}\n' "$COMMIT_C" > "$TMP/tag-blob.json"

run_resolve() {
	RELEASES_FILE="$1"; REF_FILE="$2"; TAG_FILE="${3:-$TMP/tag-object.json}"
	: > "$TMP/out"; : > "$TMP/err"
	(
		cd "$ROOT" &&
			env -i \
				PATH="$TMP/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin" \
				HOME="${HOME:-/tmp}" TMPDIR="$TMP" \
				GITHUB_REPOSITORY="example/repo" \
				FAKE_GH_RELEASES_FILE="$RELEASES_FILE" \
				FAKE_GH_REF_FILE="$REF_FILE" \
				FAKE_GH_TAG_FILE="$TAG_FILE" \
				sh ./scripts/resolve-project-release.sh
	) >"$TMP/out" 2>"$TMP/err"
}

if run_resolve "$TMP/releases-empty.json" "$TMP/ref-lightweight.json" &&
	[ "$(cat "$TMP/out")" = "status=no_project_release" ]; then
	ok "resolve: empty release list reports no_project_release"
else
	bad "resolve: empty release list failed: $(cat "$TMP/out" 2>/dev/null) $(cat "$TMP/err" 2>/dev/null)"
fi

if run_resolve "$TMP/releases-only-unpublished.json" "$TMP/ref-lightweight.json" &&
	[ "$(cat "$TMP/out")" = "status=no_project_release" ]; then
	ok "resolve: draft and prerelease Releases are ignored"
else
	bad "resolve: draft/prerelease filtering failed: $(cat "$TMP/out" 2>/dev/null) $(cat "$TMP/err" 2>/dev/null)"
fi

if run_resolve "$TMP/releases-mixed.json" "$TMP/ref-lightweight.json" &&
	grep -Fxq 'status=project_release_exists' "$TMP/out" &&
	grep -Fxq 'tag=v0.2.0' "$TMP/out" &&
	grep -Fxq "commit=$COMMIT_A" "$TMP/out"; then
	ok "resolve: latest published Release selected by published_at with lightweight tag commit"
else
	bad "resolve: mixed releases failed: $(cat "$TMP/out" 2>/dev/null) $(cat "$TMP/err" 2>/dev/null)"
fi

if run_resolve "$TMP/releases-mixed.json" "$TMP/ref-annotated.json" "$TMP/tag-object.json" &&
	grep -Fxq 'tag=v0.2.0' "$TMP/out" &&
	grep -Fxq "commit=$COMMIT_C" "$TMP/out"; then
	ok "resolve: annotated tag is dereferenced to its commit"
else
	bad "resolve: annotated tag resolution failed: $(cat "$TMP/out" 2>/dev/null) $(cat "$TMP/err" 2>/dev/null)"
fi

expect_fail() {
	label="$1"; shift
	if run_resolve "$@"; then
		bad "resolve: $label accepted: $(cat "$TMP/out" 2>/dev/null)"
	elif [ -s "$TMP/out" ]; then
		bad "resolve: $label emitted stdout on failure: $(cat "$TMP/out" 2>/dev/null)"
	else
		ok "resolve fails closed: $label"
	fi
}

expect_fail "non-array releases response" "$TMP/releases-not-array.json" "$TMP/ref-lightweight.json"
expect_fail "invalid JSON releases response" "$TMP/releases-broken.json" "$TMP/ref-lightweight.json"
expect_fail "malformed published tag" "$TMP/releases-bad-tag.json" "$TMP/ref-lightweight.json"
expect_fail "malformed published_at" "$TMP/releases-bad-date.json" "$TMP/ref-lightweight.json"
expect_fail "null published tag" "$TMP/releases-null-tag.json" "$TMP/ref-lightweight.json"
expect_fail "tag object points to blob" "$TMP/releases-mixed.json" "$TMP/ref-annotated.json" "$TMP/tag-blob.json"

# API failures: releases list and tag resolution must fail closed.
if (
	cd "$ROOT" &&
		env -i PATH="$TMP/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin" \
			HOME="${HOME:-/tmp}" TMPDIR="$TMP" GITHUB_REPOSITORY="example/repo" \
			FAKE_GH_RELEASES_RC=1 FAKE_GH_RELEASES_FILE="$TMP/releases-mixed.json" \
			FAKE_GH_REF_FILE="$TMP/ref-lightweight.json" \
			sh ./scripts/resolve-project-release.sh >"$TMP/out" 2>"$TMP/err"
); then
	bad "resolve: releases API failure accepted"
else
	ok "resolve fails closed: releases API failure"
fi
if (
	cd "$ROOT" &&
		env -i PATH="$TMP/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin" \
			HOME="${HOME:-/tmp}" TMPDIR="$TMP" GITHUB_REPOSITORY="example/repo" \
			FAKE_GH_REF_RC=1 FAKE_GH_RELEASES_FILE="$TMP/releases-mixed.json" \
			FAKE_GH_REF_FILE="$TMP/ref-lightweight.json" \
			sh ./scripts/resolve-project-release.sh >"$TMP/out" 2>"$TMP/err"
); then
	bad "resolve: tag ref API failure accepted"
else
	ok "resolve fails closed: tag ref API failure"
fi

# Input validation.
if (
	cd "$ROOT" &&
		env -i PATH="$TMP/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin" \
			HOME="${HOME:-/tmp}" TMPDIR="$TMP" GITHUB_REPOSITORY="not-a-repo" \
			FAKE_GH_RELEASES_FILE="$TMP/releases-mixed.json" \
			FAKE_GH_REF_FILE="$TMP/ref-lightweight.json" \
			sh ./scripts/resolve-project-release.sh >"$TMP/out" 2>"$TMP/err"
); then
	bad "resolve: malformed GITHUB_REPOSITORY accepted"
else
	ok "resolve fails closed: malformed GITHUB_REPOSITORY"
fi

if [ "$fail" -ne 0 ]; then
	echo "CI resolve release tests: FAILED" >&2
	exit 1
fi
echo "CI resolve release tests: OK"
