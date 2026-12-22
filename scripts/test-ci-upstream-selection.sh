#!/bin/sh
# Offline tests for upstream selection and snapshot assembly:
# detect-upstream.sh (GitHub Release publication validation + Git tag commit)
# and assemble.sh (explicit snapshot + local/remote commit verification).
# Uses only temporary git repositories and a fake gh; no network.
set -eu
# CI exports build identity through GITHUB_ENV before verify.sh runs helper
# tests. Clear it here too so this script is safe when invoked standalone:
# negative assemble cases must fail for their intended reason and must never
# resolve a destination under a real .build/<upstream tag>.
unset UPSTREAM_TAG UPSTREAM_COMMIT EXPECTED_UPSTREAM_COMMIT \
	REQUIRE_EXPECTED_UPSTREAM_COMMIT EXPECTED_GO_VERSION \
	UPSTREAM_LOCAL UPSTREAM_REPO VERIFY_SKIP_ASSEMBLE
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"
mkdir -p "$ROOT/.build"
TMP="$(mktemp -d "$ROOT/.build/citest.XXXXXX")"
ASSEMBLE_TEST_TAG="1999.9.9"
cleanup() {
	rm -rf "$ROOT/.build/$ASSEMBLE_TEST_TAG" "$TMP" 2>/dev/null || true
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
# Offline fake GitHub Releases API for detect-upstream.sh.
DETECT_GH_BIN="$TMP/detect-gh"
mkdir -p "$DETECT_GH_BIN"
cat > "$DETECT_GH_BIN/gh" <<'DETECT_GH_FAKE'
#!/bin/sh
set -eu
[ "${1:-}" = "api" ] || { echo "fake gh: unsupported command" >&2; exit 1; }
if [ -n "${FAKE_GH_ERROR:-}" ]; then
	echo "fake gh api failure: $FAKE_GH_ERROR" >&2
	exit 1
fi
case " $* " in
	*" --paginate "*) ;;
	*) echo "fake gh: missing --paginate" >&2; exit 1 ;;
esac
case " $* " in
	*"releases?per_page=100"*) ;;
	*) echo "fake gh: unexpected releases path" >&2; exit 1 ;;
esac
case "$*" in
	*draft*prerelease*published_at*) ;;
	*) echo "fake gh: missing release publication fields in jq filter" >&2; exit 1 ;;
esac
cat "${FAKE_RELEASES_FILE:?}"
DETECT_GH_FAKE
chmod +x "$DETECT_GH_BIN/gh"
detect_run() {
	printf '%b' "$1" > "$TMP/releases.tsv"
	repo="$2"
	shift 2
	PATH="$DETECT_GH_BIN:$PATH" FAKE_RELEASES_FILE="$TMP/releases.tsv" UPSTREAM_REPO="$repo" \
		"$ROOT/scripts/detect-upstream.sh" "$@"
}
detect_fail() {
	printf '%b' "$1" > "$TMP/releases.tsv"
	repo="$2"
	shift 2
	PATH="$DETECT_GH_BIN:$PATH" FAKE_RELEASES_FILE="$TMP/releases.tsv" UPSTREAM_REPO="$repo" \
		"$ROOT/scripts/detect-upstream.sh" "$@" >/dev/null 2>&1
}
# --- detect-upstream: annotated tag resolves to the peeled commit ---
R="$TMP/annot"; init_repo "$R"
git -C "$R" tag -a 2026.2.0 -m annotated
want="$(git -C "$R" rev-parse '2026.2.0^{}')"
out="$(detect_run '2026.2.0	false	false	2026-12-19T00:00:00Z\n' "$R")"
if [ "$(field "$out" tag)" = "2026.2.0" ] && [ "$(field "$out" commit)" = "$want" ]; then
	ok "detect: annotated tag -> peeled commit"
else
	bad "detect: annotated tag (got $(field "$out" tag)/$(field "$out" commit), want 2026.2.0/$want)"
fi
# --- detect-upstream: lightweight tag resolves to its commit ---
R="$TMP/light"; init_repo "$R"
git -C "$R" tag 2026.3.0
want="$(git -C "$R" rev-parse '2026.3.0')"
out="$(detect_run '2026.3.0	false	false	2026-12-19T00:00:00Z\n' "$R")"
if [ "$(field "$out" tag)" = "2026.3.0" ] && [ "$(field "$out" commit)" = "$want" ]; then
	ok "detect: lightweight tag -> its commit"
else
	bad "detect: lightweight tag (got $(field "$out" tag)/$(field "$out" commit), want 2026.3.0/$want)"
fi
# --- detect-upstream: highest published stable by version sort (2026.2.0 < 2026.12.0) ---
R="$TMP/latest"; init_repo "$R"
git -C "$R" tag -a 2026.2.0 -m a
git -C "$R" commit --allow-empty -qm c2
want="$(git -C "$R" rev-parse HEAD)"
git -C "$R" tag 2026.12.0
out="$(detect_run '2026.2.0	false	false	2026-12-18T00:00:00Z\n2026.12.0	false	false	2026-12-19T00:00:00Z\n' "$R")"
if [ "$(field "$out" tag)" = "2026.12.0" ] && [ "$(field "$out" commit)" = "$want" ]; then
	ok "detect: picks 2026.12.0 over 2026.2.0"
else
	bad "detect: latest stable (got $(field "$out" tag)/$(field "$out" commit), want 2026.12.0/$want)"
fi
# --- detect-upstream: draft/prerelease/unpublished tags ignored ---
R="$TMP/pre"; init_repo "$R"
git -C "$R" tag 2026.3.0
git -C "$R" commit --allow-empty -qm c2
git -C "$R" tag 2026.4.0-rc1
git -C "$R" tag 2026.4.0
git -C "$R" tag 2026.5.0
git -C "$R" tag 2026.6.0
out="$(detect_run '2026.3.0	false	false	2026-12-18T00:00:00Z\n2026.4.0-rc1	false	true	2026-12-19T00:00:00Z\n2026.4.0	false	true	2026-12-19T00:00:00Z\n2026.5.0	true	false	\n' "$R")"
if [ "$(field "$out" tag)" = "2026.3.0" ]; then
	ok "detect: draft, prerelease and unreleased tags ignored"
else
	bad "detect: draft/prerelease ignored (got $(field "$out" tag), want 2026.3.0)"
fi
# --- detect-upstream: no published stable release -> failure ---
R="$TMP/empty"; init_repo "$R"
git -C "$R" tag 2026.12.0
if detect_fail '2026.12.0	true	false	\n2026.12.1	false	true	2026-12-19T00:00:00Z\n' "$R"; then
	bad "detect: no published stable release should fail"
else
	ok "detect: no published stable release fails closed"
fi
if detect_fail '' "$R"; then
	bad "detect: empty releases should fail"
else
	ok "detect: empty releases fails closed"
fi
# --- detect-upstream: release tag must resolve in Git ---
R="$TMP/missing-tag"; init_repo "$R"
git -C "$R" tag 2026.12.0
if detect_fail '2026.12.1	false	false	2026-12-19T00:00:00Z\n' "$R"; then
	bad "detect: release tag missing from Git should fail"
else
	ok "detect: release tag/tag commit correspondence enforced"
fi
# --- detect-upstream: GitHub API failures fail closed (no old-version fallback) ---
R="$TMP/api-fail"; init_repo "$R"; git -C "$R" tag 2026.12.0
api_fail_ok=1
for code in 404 401 403 429 500 503 network; do
	printf '2026.12.0\tfalse\tfalse\t2026-12-19T00:00:00Z\n' > "$TMP/releases.tsv"
	if PATH="$DETECT_GH_BIN:$PATH" FAKE_RELEASES_FILE="$TMP/releases.tsv" FAKE_GH_ERROR="$code" \
		UPSTREAM_REPO="$R" "$ROOT/scripts/detect-upstream.sh" >/dev/null 2>&1; then
		bad "detect: GitHub API failure $code accepted"
		api_fail_ok=0
		break
	fi
done
[ "$api_fail_ok" = 1 ] && ok "detect: GitHub API failures fail closed"
# --- detect-upstream: explicit version can only assert the latest published stable ---
R="$TMP/explicit"; init_repo "$R"
git -C "$R" tag 2026.2.0; git -C "$R" commit --allow-empty -qm c2; git -C "$R" tag 2026.12.0
want="$(git -C "$R" rev-parse 2026.12.0)"
out="$(detect_run '2026.2.0	false	false	2026-12-18T00:00:00Z\n2026.12.0	false	false	2026-12-19T00:00:00Z\n' "$R" 2026.12.0)"
[ "$(field "$out" tag)" = "2026.12.0" ] && [ "$(field "$out" commit)" = "$want" ] && ok "detect: explicit latest stable assertion accepted" || bad "detect: explicit latest stable assertion failed"
if detect_fail '2026.2.0	false	false	2026-12-18T00:00:00Z\n2026.12.0	false	false	2026-12-19T00:00:00Z\n' "$R" 2026.2.0; then
	bad "detect: explicit older stable version accepted"
else
	ok "detect: explicit older stable version rejected"
fi
bad_explicit_ok=1; for badver in 2026.99.0 2026.2 v2026.2.0 2026.2.0-rc1 2026.2.0-preview1 2026.2.0-dev 02.2.0; do if detect_fail '2026.2.0	false	false	2026-12-18T00:00:00Z\n2026.12.0	false	false	2026-12-19T00:00:00Z\n' "$R" "$badver"; then bad "detect: invalid or unpublished explicit version accepted: $badver"; bad_explicit_ok=0; break; fi; done
[ "$bad_explicit_ok" = 1 ] && ok "detect: invalid, missing and unpublished explicit versions rejected"
# --- detect-upstream: malformed API response fails closed ---
if detect_fail '2026.12.0\tmaybe\tfalse\t2026-12-19T00:00:00Z\n' "$R"; then
	bad "detect: malformed release status accepted"
else
	ok "detect: malformed release status fails closed"
fi
# --- assemble: explicit snapshot required (no upstream.lock fallback) ---
# Negative cases pin an empty UPSTREAM_TAG and a synthetic tag, and point the
# upstreams at a non-existent path, so they cannot mutate a real .build tree.
if UPSTREAM_TAG= EXPECTED_UPSTREAM_COMMIT=0000000000000000000000000000000000000000 \
	UPSTREAM_LOCAL="$TMP/does-not-exist" UPSTREAM_REPO="$TMP/does-not-exist" \
	"$ROOT/scripts/assemble.sh" >"$TMP/assemble-missing-tag.out" 2>&1; then
	bad "assemble: missing tag should fail even with upstream.lock"
elif ! grep -q 'no upstream tag' "$TMP/assemble-missing-tag.out"; then
	bad "assemble: missing tag failed for unexpected reason: $(cat "$TMP/assemble-missing-tag.out")"
else
	ok "assemble: missing tag fails"
fi
if UPSTREAM_TAG= EXPECTED_UPSTREAM_COMMIT= \
	UPSTREAM_LOCAL="$TMP/does-not-exist" UPSTREAM_REPO="$TMP/does-not-exist" \
	"$ROOT/scripts/assemble.sh" "$ASSEMBLE_TEST_TAG" >"$TMP/assemble-missing-commit.out" 2>&1; then
	bad "assemble: missing expected commit should fail"
elif ! grep -q 'EXPECTED_UPSTREAM_COMMIT is required' "$TMP/assemble-missing-commit.out"; then
	bad "assemble: missing expected commit failed for unexpected reason: $(cat "$TMP/assemble-missing-commit.out")"
else
	ok "assemble: missing expected commit fails"
fi
# --- assemble: local residual tag must match expected commit, not just tag name ---
R="$TMP/local-wrong"; init_repo "$R"; git -C "$R" tag "$ASSEMBLE_TEST_TAG"
if EXPECTED_UPSTREAM_COMMIT=0000000000000000000000000000000000000000 \
	UPSTREAM_LOCAL="$R" UPSTREAM_REPO="$TMP/does-not-exist" \
	"$ROOT/scripts/assemble.sh" "$ASSEMBLE_TEST_TAG" >/dev/null 2>&1; then
	bad "assemble: residual local tag with different commit accepted"
else
	ok "assemble: residual local tag commit mismatch fails closed"
fi
# --- assemble: local tag must resolve to a commit object ---
R="$TMP/local-tree"; init_repo "$R"
TREE="$(git -C "$R" rev-parse 'HEAD^{tree}')"
git -C "$R" tag "$ASSEMBLE_TEST_TAG" "$TREE"
if EXPECTED_UPSTREAM_COMMIT="$(git -C "$R" rev-parse HEAD)" \
	UPSTREAM_LOCAL="$R" UPSTREAM_REPO="$TMP/does-not-exist" \
	"$ROOT/scripts/assemble.sh" "$ASSEMBLE_TEST_TAG" >/dev/null 2>&1; then
	bad "assemble: local tag pointing at a tree accepted"
else
	ok "assemble: local tag object type mismatch fails closed"
fi
# --- assemble: expected commit mismatch on remote clone -> failure ---
R="$TMP/assemble"; init_repo "$R"
git -C "$R" tag "$ASSEMBLE_TEST_TAG"
if EXPECTED_UPSTREAM_COMMIT=0000000000000000000000000000000000000000 \
	UPSTREAM_LOCAL="$TMP/does-not-exist" UPSTREAM_REPO="$R" \
	"$ROOT/scripts/assemble.sh" "$ASSEMBLE_TEST_TAG" >/dev/null 2>&1; then
	bad "assemble: commit mismatch should fail"
else
	ok "assemble: remote clone commit mismatch fails closed"
fi
# --- upstream.lock is no longer a build input for these scripts ---
lock_consumer=""
for f in assemble.sh verify.sh check-patch-boundary.sh make-patches.sh; do
	if grep -v '^[[:space:]]*#' "$ROOT/scripts/$f" | grep -q 'upstream\.lock'; then
		lock_consumer="$f"
	fi
done
if [ -z "$lock_consumer" ]; then
	ok "scripts: build/helper paths do not source upstream version from upstream.lock"
else
	bad "scripts: upstream.lock still selects or gates build version in $lock_consumer"
fi

# --- verify.sh requires explicit snapshot identity and rejects mismatches ---
if EXPECTED_UPSTREAM_COMMIT= "$ROOT/scripts/verify.sh" 2026.12.0 >/dev/null 2>&1; then
	bad "verify: missing expected commit should fail"
else
	ok "verify: missing expected commit fails closed"
fi
if EXPECTED_UPSTREAM_COMMIT="$(printf '%040s' '' | tr ' ' '0')" "$ROOT/scripts/verify.sh" >/dev/null 2>&1; then
	bad "verify: missing tag should fail"
else
	ok "verify: missing tag fails closed"
fi
if UPSTREAM_TAG=2026.12.1 EXPECTED_UPSTREAM_COMMIT="$(printf '%040s' '' | tr ' ' '0')" \
	"$ROOT/scripts/verify.sh" 2026.12.0 >/dev/null 2>&1; then
	bad "verify: UPSTREAM_TAG mismatch accepted"
else
	ok "verify: UPSTREAM_TAG mismatch fails closed"
fi
if UPSTREAM_COMMIT=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa \
	EXPECTED_UPSTREAM_COMMIT="$(printf '%040s' '' | tr ' ' '0')" \
	"$ROOT/scripts/verify.sh" 2026.12.0 >/dev/null 2>&1; then
	bad "verify: UPSTREAM_COMMIT mismatch accepted"
else
	ok "verify: UPSTREAM_COMMIT mismatch fails closed"
fi
if UPSTREAM_TAG= "$ROOT/scripts/check-patch-boundary.sh" >/dev/null 2>&1; then
	bad "patch-boundary: missing tag accepted"
else
	ok "patch-boundary: missing tag fails closed"
fi
if UPSTREAM_TAG= "$ROOT/scripts/make-patches.sh" >/dev/null 2>&1; then
	bad "make-patches: missing tag accepted"
else
	ok "make-patches: missing tag fails closed"
fi

# --- env isolation: exported CI build identity must not redirect negative
# assemble tests at a preassembled .build/<tag> tree ---
if [ -z "${CFC_SKIP_ENV_ISOLATION_REGRESSION:-}" ]; then
	ISO="$TMP/env-isolation"
	mkdir -p "$ISO/.build/2099.1.1/cache"
	cp -a "$ROOT/scripts" "$ISO/scripts"
	cp -a "$ROOT/patches" "$ISO/patches"
	cp "$ROOT/upstream.lock" "$ISO/upstream.lock"
	printf 'sentinel\n' > "$ISO/.build/2099.1.1/cache/sentinel.go"
	printf 'keep\n' > "$ISO/.build/2099.1.1/marker"
	iso_before="$(find "$ISO/.build/2099.1.1" -type f | sort | tr '\n' ';')"
	iso_rc=0
	env CFC_SKIP_ENV_ISOLATION_REGRESSION=1 \
		UPSTREAM_TAG=2099.1.1 \
		UPSTREAM_COMMIT=73fc76dfd2d2af8e9714d0b31fbb81b95e4f40df \
		EXPECTED_UPSTREAM_COMMIT=73fc76dfd2d2af8e9714d0b31fbb81b95e4f40df \
		REQUIRE_EXPECTED_UPSTREAM_COMMIT=1 EXPECTED_GO_VERSION=go1.27.5 \
		VERIFY_SKIP_ASSEMBLE=1 UPSTREAM_LOCAL="$TMP/no-upstream" UPSTREAM_REPO="$TMP/no-upstream" \
		sh "$ISO/scripts/test-ci-upstream-selection.sh" >"$TMP/iso.out" 2>&1 || iso_rc=1
	if [ "$iso_rc" -eq 0 ] && grep -q 'CI upstream selection tests: OK' "$TMP/iso.out"; then
		ok "env isolation: helper tests pass with exported CI build identity"
	else
		bad "env isolation: helper tests failed with exported CI build identity: $(cat "$TMP/iso.out")"
	fi
	iso_after="$(find "$ISO/.build/2099.1.1" -type f 2>/dev/null | sort | tr '\n' ';')"
	if [ "$iso_after" = "$iso_before" ] && [ "$(cat "$ISO/.build/2099.1.1/marker" 2>/dev/null)" = "keep" ] && [ "$(cat "$ISO/.build/2099.1.1/cache/sentinel.go" 2>/dev/null)" = "sentinel" ]; then
		ok "env isolation: exported build identity leaves .build target untouched"
	else
		bad "env isolation: exported build identity modified or removed .build target"
	fi
fi

if [ "$fail" -ne 0 ]; then
	echo "CI upstream selection tests: FAILED" >&2
	exit 1
fi
echo "CI upstream selection tests: OK"
