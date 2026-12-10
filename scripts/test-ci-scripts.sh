#!/bin/sh
# Offline tests for the CI helper scripts: detect-upstream.sh, assemble.sh and
# check-patch-boundary.sh. Uses only temporary git repositories; no network.
set -eu

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"
mkdir -p "$ROOT/.build"
TMP="$(mktemp -d "$ROOT/.build/citest.XXXXXX")"
ASSEMBLE_TEST_TAG="1999.9.9"
CB_TAG="cbtest-$$"

cleanup() {
	rm -rf "$ROOT/.build/$ASSEMBLE_TEST_TAG" "$ROOT/.build/$CB_TAG" "$TMP" 2>/dev/null || true
}
trap cleanup EXIT INT TERM

fail=0
ok() { printf 'ok - %s\n' "$1"; }
bad() { printf 'not ok - %s\n' "$1" >&2; fail=1; }

init_repo() {
	git init -q "$1"
	git -C "$1" config user.email t@example.com
	git -C "$1" config user.name t
	printf 'x\n' > "$1/f"
	git -C "$1" add f
	git -C "$1" commit -qm c1
}

# field <output> <key>: read a key=value line from detect-upstream output.
field() { printf '%s\n' "$1" | awk -F= -v k="$2" '$1==k{print $2; exit}'; }

# --- detect-upstream: annotated tag resolves to the peeled commit ---
R="$TMP/annot"; init_repo "$R"
git -C "$R" tag -a 2026.2.0 -m annotated
want="$(git -C "$R" rev-parse '2026.2.0^{}')"
out="$(UPSTREAM_REPO="$R" "$ROOT/scripts/detect-upstream.sh")"
if [ "$(field "$out" tag)" = "2026.2.0" ] && [ "$(field "$out" commit)" = "$want" ]; then
	ok "detect: annotated tag -> peeled commit"
else
	bad "detect: annotated tag (got $(field "$out" tag)/$(field "$out" commit), want 2026.2.0/$want)"
fi

# --- detect-upstream: lightweight tag resolves to its commit ---
R="$TMP/light"; init_repo "$R"
git -C "$R" tag 2026.3.0
want="$(git -C "$R" rev-parse '2026.3.0')"
out="$(UPSTREAM_REPO="$R" "$ROOT/scripts/detect-upstream.sh")"
if [ "$(field "$out" tag)" = "2026.3.0" ] && [ "$(field "$out" commit)" = "$want" ]; then
	ok "detect: lightweight tag -> its commit"
else
	bad "detect: lightweight tag (got $(field "$out" tag)/$(field "$out" commit), want 2026.3.0/$want)"
fi

# --- detect-upstream: highest stable by version sort (2026.2.0 < 2026.12.0) ---
R="$TMP/latest"; init_repo "$R"
git -C "$R" tag -a 2026.2.0 -m a
git -C "$R" commit --allow-empty -qm c2
want="$(git -C "$R" rev-parse HEAD)"
git -C "$R" tag 2026.12.0
out="$(UPSTREAM_REPO="$R" "$ROOT/scripts/detect-upstream.sh")"
if [ "$(field "$out" tag)" = "2026.12.0" ] && [ "$(field "$out" commit)" = "$want" ]; then
	ok "detect: picks 2026.12.0 over 2026.2.0"
else
	bad "detect: latest stable (got $(field "$out" tag)/$(field "$out" commit), want 2026.12.0/$want)"
fi

# --- detect-upstream: prerelease ignored ---
R="$TMP/pre"; init_repo "$R"
git -C "$R" tag 2026.3.0
git -C "$R" commit --allow-empty -qm c2
git -C "$R" tag 2026.4.0-rc1
out="$(UPSTREAM_REPO="$R" "$ROOT/scripts/detect-upstream.sh")"
if [ "$(field "$out" tag)" = "2026.3.0" ]; then
	ok "detect: prerelease ignored"
else
	bad "detect: prerelease ignored (got $(field "$out" tag), want 2026.3.0)"
fi

# --- detect-upstream: no stable tags -> failure ---
R="$TMP/empty"; init_repo "$R"
if UPSTREAM_REPO="$R" "$ROOT/scripts/detect-upstream.sh" >/dev/null 2>&1; then
	bad "detect: no tags should fail"
else
	ok "detect: no tags fails"
fi

# --- assemble: REQUIRE=1 with empty expected -> failure (before any FS work) ---
if EXPECTED_UPSTREAM_COMMIT= REQUIRE_EXPECTED_UPSTREAM_COMMIT=1 \
	"$ROOT/scripts/assemble.sh" 2026.12.0 >/dev/null 2>&1; then
	bad "assemble: REQUIRE with empty expected should fail"
else
	ok "assemble: REQUIRE with empty expected fails"
fi

# --- assemble: expected commit mismatch -> failure ---
R="$TMP/assemble"; init_repo "$R"
git -C "$R" tag "$ASSEMBLE_TEST_TAG"
if EXPECTED_UPSTREAM_COMMIT=0000000000000000000000000000000000000000 \
	REQUIRE_EXPECTED_UPSTREAM_COMMIT=1 \
	UPSTREAM_LOCAL="$TMP/does-not-exist" UPSTREAM_REPO="$R" \
	"$ROOT/scripts/assemble.sh" "$ASSEMBLE_TEST_TAG" >/dev/null 2>&1; then
	bad "assemble: commit mismatch should fail"
else
	ok "assemble: commit mismatch fails"
fi

# --- check-patch-boundary: HEAD base, tracked whitelist + untracked handling ---
CB="$ROOT/.build/$CB_TAG"
mkdir -p "$CB/proxy"
git init -q "$CB"
git -C "$CB" config user.email t@example.com
git -C "$CB" config user.name t
printf 'a\n' > "$CB/proxy/proxy.go"
printf 'k\n' > "$CB/keep.txt"
git -C "$CB" add -A
git -C "$CB" commit -qm base
printf 'b\n' >> "$CB/proxy/proxy.go"   # whitelisted tracked change
mkdir -p "$CB/cache"; printf 'c\n' > "$CB/cache/x"   # allowed untracked
if "$ROOT/scripts/check-patch-boundary.sh" "$CB_TAG" >/dev/null 2>&1; then
	ok "patch-boundary: whitelisted change + cache/ allowed"
else
	bad "patch-boundary: whitelisted change + cache/ wrongly rejected"
fi
printf 'd\n' > "$CB/evil.go"           # disallowed untracked
if "$ROOT/scripts/check-patch-boundary.sh" "$CB_TAG" >/dev/null 2>&1; then
	bad "patch-boundary: untracked violation should fail"
else
	ok "patch-boundary: untracked violation rejected"
fi

if [ "$fail" -ne 0 ]; then
	echo "CI helper script tests: FAILED" >&2
	exit 1
fi
echo "CI helper script tests: OK"
