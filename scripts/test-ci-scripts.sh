#!/bin/sh
# Offline tests for the CI helper scripts: check-patch-boundary.sh,
# image-identity.sh and workflow/helper contracts. Uses temporary state and
# fakes; no real network or Docker daemon.
set -eu
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"
mkdir -p "$ROOT/.build"
TMP="$(mktemp -d "$ROOT/.build/citest.XXXXXX")"
CB_TAG="cbtest-$$"
cleanup() {
	rm -rf "$ROOT/.build/$CB_TAG" "$TMP" 2>/dev/null || true
}
trap cleanup EXIT INT TERM
fail=0
ok() { printf 'ok - %s\n' "$1"; }
bad() { printf 'not ok - %s\n' "$1" >&2; fail=1; }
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
# --- imageidentity tool and image-identity.sh orchestration (fake docker/gh) ---
II_TMP="$TMP/imageidentity"
mkdir -p "$II_TMP"
II_BIN="$TMP/imageidentity-bin"
if ! (cd "$ROOT" && go build -o "$II_BIN" ./scripts/imageidentity/main.go) >/dev/null 2>&1; then
	bad "imageidentity: build failed"
else
	ok "imageidentity: tool built for CLI tests"
fi

FAKEBIN="$TMP/fakebin"
mkdir -p "$FAKEBIN"
cat > "$FAKEBIN/docker" <<'FAKE_DOCKER'
#!/bin/sh
set -eu
state="${FAKE_DOCKER_STATE:?}"
cmd="${1:-}"
shift || true
case "$cmd" in
	image)
		sub="${1:-}"
		shift || true
		fmt=""
		img=""
		while [ $# -gt 0 ]; do
			case "$1" in
				--format) fmt="$2"; shift 2 ;;
				*) img="$1"; shift ;;
			esac
		done
		[ "$sub" = "inspect" ] || exit 1
		case "$img" in *@*) pulled=1 ;; *) pulled=0 ;; esac
		case "$fmt" in
			*Config.Labels*)
				if [ "$pulled" = 1 ] && [ -f "$state/pulled-labels.json" ]; then cat "$state/pulled-labels.json"; else cat "$state/labels.json"; fi ;;
			*.Id*)
				if [ "$pulled" = 1 ] && [ -f "$state/pulled-image-id" ]; then cat "$state/pulled-image-id"; else cat "$state/image-id"; fi ;;
			*) exit 1 ;;
		esac ;;
	create) echo "fake-cid-1" ;;
	cp)
		if [ "${FAKE_FAIL_CP:-0}" = 1 ]; then echo "fake cp fail" >&2; exit 1; fi
		cp "$state/embedded-binary" "$2" ;;
	rm) exit 0 ;;
	push)
		tag="${1:-}"
		echo "$tag" >> "$state/pushed.log"
		if [ -n "${FAKE_PUSH_FAIL_TAG:-}" ] && [ "$tag" = "$FAKE_PUSH_FAIL_TAG" ]; then
			echo "fake push failed for $tag" >&2
			exit 1
		fi
		dig="$(awk -F'|' -v t="$tag" '$1==t{print $2; exit}' "$state/push-digests")"
		sz="$(awk -F'|' -v t="$tag" '$1==t{print $2; exit}' "$state/push-sizes")"
		if [ "${FAKE_PUSH_NO_DIGEST:-0}" = 1 ]; then echo "$tag: pushed"; exit 0; fi
		echo "$tag: digest: $dig size: $sz" ;;
	buildx)
		sub="${1:-}"
		shift || true
		[ "$sub" = "imagetools" ] || exit 0
		raw=0
		tag=""
		while [ $# -gt 0 ]; do
			case "$1" in
				--raw) raw=1; shift ;;
				--format) shift 2 ;;
				*) tag="$1"; shift ;;
			esac
		done
		[ "$raw" = 1 ] || { echo "fake buildx: only --raw is supported" >&2; exit 1; }
		if [ -n "${FAKE_INSPECT_FAIL_TAG:-}" ] && [ "$tag" = "$FAKE_INSPECT_FAIL_TAG" ]; then
			echo "fake inspect failed for $tag" >&2
			exit 1
		fi
		key="$(printf '%s' "$tag" | tr '/:' '__')"
		if [ -f "$state/raw-$key.json" ]; then cat "$state/raw-$key.json"; else cat "$state/raw-manifest.json"; fi ;;
	pull)
		if [ "${FAKE_PULL_FAIL:-0}" = 1 ]; then echo "fake pull failed" >&2; exit 1; fi
		exit 0 ;;
	*) echo "fake docker unsupported: $cmd" >&2; exit 1 ;;
esac
FAKE_DOCKER
cat > "$FAKEBIN/gh" <<'FAKE_GH'
#!/bin/sh
set -eu
state="${FAKE_GH_STATE:?}"
[ "${1:-}" = "release" ] || exit 1
shift
cmd="${1:-}"
shift || true
case "$cmd" in
	view)
		tag=""
		while [ $# -gt 0 ]; do
			case "$1" in
				--repo) shift 2 ;;
				-*) shift ;;
				*) [ -n "$tag" ] || tag="$1"; shift ;;
			esac
		done
		if [ "${FAKE_GH_RELEASE_EXISTS:-0}" = 1 ]; then exit 0; else echo "release $tag not found" >&2; exit 1; fi ;;
	create|upload)
		fail=0
		if [ "$cmd" = create ] && [ "${FAKE_GH_CREATE_FAIL:-0}" = 1 ]; then fail=1; fi
		if [ "$cmd" = upload ] && [ "${FAKE_GH_UPLOAD_FAIL:-0}" = 1 ]; then fail=1; fi
		tag=""
		while [ $# -gt 0 ]; do
			case "$1" in
				--repo) shift 2 ;;
				-*) shift ;;
				*)
					if [ -z "$tag" ]; then tag="$1"; elif [ "$fail" = 0 ]; then
						mkdir -p "$state/release"
						cp "$1" "$state/release/"
					fi
					shift ;;
			esac
		done
		if [ "$fail" = 1 ]; then echo "fake release $cmd failed for $tag" >&2; exit 1; fi ;;
	download)
		dir=""
		while [ $# -gt 0 ]; do
			case "$1" in
				--repo) shift 2 ;;
				--dir) dir="$2"; shift 2 ;;
				-*) shift ;;
				*) shift ;;
			esac
		done
		if [ "${FAKE_GH_DOWNLOAD_FAIL:-0}" = 1 ]; then echo "fake download failed" >&2; exit 1; fi
		mkdir -p "$dir"
		cp "$state/release/"* "$dir/" 2>/dev/null || true
		if [ "${FAKE_GH_CORRUPT_DOWNLOAD:-0}" = 1 ] && [ -f "$dir/cloudflared-linux-amd64" ]; then
			printf 'x' >> "$dir/cloudflared-linux-amd64"
		fi ;;
	*) echo "fake gh unsupported: $cmd" >&2; exit 1 ;;
esac
FAKE_GH
chmod +x "$FAKEBIN/docker" "$FAKEBIN/gh"

TEST_SOURCE="https://github.com/example/repo"
FIX="$II_TMP/fixture"
mkdir -p "$FIX"
printf 'fake-binary-content' > "$FIX/cloudflared-linux-amd64"
BIN_SHA="$(sha256sum "$FIX/cloudflared-linux-amd64" | awk '{print $1}')"
BIN_SIZE="$(wc -c < "$FIX/cloudflared-linux-amd64" | tr -d '[:space:]')"
H40A="$(printf '%040s' '' | tr ' ' a)"
H40B="$(printf '%040s' '' | tr ' ' b)"
H64C="$(printf '%064s' '' | tr ' ' c)"
H64D="$(printf '%064s' '' | tr ' ' d)"
H64E="$(printf '%064s' '' | tr ' ' e)"
H64F="$(printf '%064s' '' | tr ' ' f)"
H64_1="$(printf '%064s' '' | tr ' ' 1)"
H64_2="$(printf '%064s' '' | tr ' ' 2)"
H64_3="$(printf '%064s' '' | tr ' ' 3)"
H64_4="$(printf '%064s' '' | tr ' ' 4)"
H64_5="$(printf '%064s' '' | tr ' ' 5)"
cat > "$FIX/build-manifest.json" <<EOF
{
  "manifest_version": "build-input-manifest-v2",
  "manifest_state": "final",
  "generated_at": "2026-12-17T00:00:00Z",
  "run_id": "run-1",
  "build_id": "run-1-1",
  "project": {
    "version": "0.1.0",
    "repository": "example/repo",
    "commit": "$H40A",
    "worktree_clean": true,
    "worktree_status_sha256": "$H64D"
  },
  "upstream": {
    "tag": "2026.12.0",
    "commit": "$H40B",
    "lock_sha256": "$H64E",
    "assembled_head": "$H40B"
  },
  "patches": {
    "files": [{"name": "0001-test.patch", "sha256": "$H64F", "size": 1}],
    "series_sha256": "$H64_1",
    "series_file_sha256": "$H64_2"
  },
  "inputs": {
    "build_dir": ".build/2026.12.0",
    "assembled_diff_sha256": "$H64_3",
    "cache_tree_sha256": "$H64_4",
    "cache_file_count": 1,
    "build_tree_sha256": "$H64_5",
    "build_tree_exclusions": [".git", "dist"]
  },
  "toolchain": {
    "go_version_output": "go version go1.27.4 linux/amd64",
    "goversion": "go1.27.4",
    "goos": "linux",
    "goarch": "amd64",
    "cgo_enabled": "0",
    "gotoolchain": "local"
  },
  "build": {
    "target": "./cmd/cloudflared",
    "goos": "linux",
    "goarch": "amd64",
    "cgo_enabled": "0",
    "goamd64": "v1",
    "go_version": "go1.27.4",
    "goflags": "",
    "gowork": "off",
    "trimpath": true,
    "buildvcs": false,
    "ldflags": ["-s", "-w"]
  },
  "base_image": {
    "reference": "cloudflare/cloudflared@sha256:$H64C",
    "digest": "sha256:$H64C",
    "platform": "linux/amd64"
  },
  "output": {
    "binary": "cloudflared-linux-amd64",
    "sha256": "$BIN_SHA",
    "size": $BIN_SIZE,
    "built_at": "2026-12-17T00:00:01Z"
  }
}
EOF
FIX_MSHA="$(sha256sum "$FIX/build-manifest.json" | awk '{print $1}')"
if "$II_BIN" expected-labels -manifest "$FIX/build-manifest.json" -manifest-sha256 "$FIX_MSHA" -source "$TEST_SOURCE" > "$FIX/labels.json"; then
	ok "imageidentity: fixture manifest accepted and labels derived"
else
	bad "imageidentity: fixture manifest rejected"
fi

setup_image_state() {
	st="$1"
	rm -rf "$st"
	mkdir -p "$st"
	cp "$FIX/labels.json" "$st/labels.json"
	cp "$FIX/cloudflared-linux-amd64" "$st/embedded-binary"
	printf '%s' '{"schemaVersion":2,"mediaType":"application/vnd.oci.image.manifest.v1+json","config":{"mediaType":"application/vnd.oci.image.config.v1+json","digest":"sha256:'"$H64E"'","size":1},"layers":[]}' > "$st/raw-manifest.json"
	RAW_SHA="sha256:$(sha256sum "$st/raw-manifest.json" | awk '{print $1}')"
	RAW_SIZE="$(wc -c < "$st/raw-manifest.json" | tr -d '[:space:]')"
	echo "sha256:$H64E" > "$st/image-id"
	cat > "$st/push-digests" <<EOF
ghcr.io/example/repo:v2026.12.0-cache.1|$RAW_SHA
ghcr.io/example/repo:latest|$RAW_SHA
EOF
	cat > "$st/push-sizes" <<EOF
ghcr.io/example/repo:v2026.12.0-cache.1|$RAW_SIZE
ghcr.io/example/repo:latest|$RAW_SIZE
EOF
	: > "$st/pushed.log"
}

run_publish() {
	st="$1"
	rec="$2"
	shift 2
	tag_lines=""
	for t in "$@"; do tag_lines="$tag_lines
$t"; done
	old_ifs="$IFS"
	IFS='
'
	set -- publish --local-image "ghcr.io/example/repo:v2026.12.0-cache.1" \
		--manifest "$FIX/build-manifest.json" --manifest-sha256 "$FIX_MSHA" \
		--source "$TEST_SOURCE" --binary "$FIX/cloudflared-linux-amd64" \
		--out-record "$rec"
	for t in $tag_lines; do set -- "$@" --tag "$t"; done
	IFS="$old_ifs"
	PATH="$FAKEBIN:$PATH" FAKE_DOCKER_STATE="$st" IMAGEIDENTITY_BIN="$II_BIN" \
		FAKE_PUSH_FAIL_TAG="${FAKE_PUSH_FAIL_TAG:-}" \
		FAKE_PUSH_NO_DIGEST="${FAKE_PUSH_NO_DIGEST:-}" \
		FAKE_INSPECT_FAIL_TAG="${FAKE_INSPECT_FAIL_TAG:-}" \
		FAKE_FAIL_CP="${FAKE_FAIL_CP:-}" \
		"$ROOT/scripts/image-identity.sh" "$@"
}

write_bundle_sums() {
	rec="$1"
	out="$2"
	{
		printf '%s  %s\n' "$FIX_MSHA" build-manifest.json
		printf '%s  %s\n' "$(sha256sum "$rec" | awk '{print $1}')" image-identity.json
		printf '%s  %s\n' "$BIN_SHA" cloudflared-linux-amd64
	} > "$out"
}

# Partial push failure in the opposite order: latest succeeded, release tag failed.
C="$II_TMP/partialpush2"
mkdir -p "$C"
setup_image_state "$C/state"
if FAKE_PUSH_FAIL_TAG="ghcr.io/example/repo:v2026.12.0-cache.1" run_publish "$C/state" "$C/image-identity.json" \
	ghcr.io/example/repo:latest ghcr.io/example/repo:v2026.12.0-cache.1 > "$C/out" 2> "$C/err"; then
	bad "image-identity: reverse partial push failure unexpectedly succeeded"
else
	if grep -q "image push failed for ghcr.io/example/repo:v2026.12.0-cache.1; already pushed tags: ghcr.io/example/repo:latest" "$C/err" &&
		[ ! -e "$C/image-identity.json" ] && grep -q ":latest" "$C/state/pushed.log"; then
		ok "image-identity: latest updated before release tag failure is reported accurately"
	else
		bad "image-identity: reverse partial push failure report inaccurate: $(cat "$C/err")"
	fi
fi

# Success path + bundle verification.
C="$II_TMP/success"
mkdir -p "$C"
setup_image_state "$C/state"
if run_publish "$C/state" "$C/image-identity.json" \
	ghcr.io/example/repo:v2026.12.0-cache.1 ghcr.io/example/repo:latest \
	> "$C/out" 2> "$C/err"; then
	if grep -q "^image_digest=$RAW_SHA$" "$C/out" && [ -f "$C/image-identity.json" ] &&
		grep -q "v2026.12.0-cache.1" "$C/state/pushed.log" && grep -q ":latest" "$C/state/pushed.log"; then
		ok "image-identity: publish verifies local/pushed tags, digest and writes record"
	else
		bad "image-identity: publish success output/record/log mismatch"
	fi
else
	bad "image-identity: publish success path failed: $(cat "$C/err")"
fi
write_bundle_sums "$C/image-identity.json" "$C/SHA256SUMS"
if "$ROOT/scripts/image-identity.sh" verify-bundle \
	--manifest "$FIX/build-manifest.json" --manifest-sha256 "$FIX_MSHA" \
	--record "$C/image-identity.json" --binary "$FIX/cloudflared-linux-amd64" \
	--sums "$C/SHA256SUMS"; then
	ok "image-identity: generated bundle passes verify-bundle"
else
	bad "image-identity: generated bundle failed verify-bundle"
fi

# Pre-push failures must not push.
C="$II_TMP/prepush"
mkdir -p "$C"
setup_image_state "$C/state"
printf '{}\n' > "$C/state/labels.json"
if run_publish "$C/state" "$C/image-identity.json" ghcr.io/example/repo:latest > "$C/out" 2> "$C/err"; then
	bad "image-identity: missing labels unexpectedly pushed"
else
	if [ ! -s "$C/state/pushed.log" ] && [ ! -e "$C/image-identity.json" ]; then
		ok "image-identity: missing labels fail-closed before push"
	else
		bad "image-identity: missing labels left push or record state"
	fi
fi
setup_image_state "$C/state"
printf 'tampered-binary' > "$C/state/embedded-binary"
if run_publish "$C/state" "$C/image-identity.json" ghcr.io/example/repo:latest > "$C/out" 2> "$C/err"; then
	bad "image-identity: tampered embedded binary unexpectedly pushed"
else
	if [ ! -s "$C/state/pushed.log" ] && [ ! -e "$C/image-identity.json" ]; then
		ok "image-identity: embedded binary mismatch fails before push"
	else
		bad "image-identity: embedded binary mismatch left push or record state"
	fi
fi

# Partial push failure: first tag pushed, second fails; accurate state reported.
C="$II_TMP/partialpush"
mkdir -p "$C"
setup_image_state "$C/state"
if FAKE_PUSH_FAIL_TAG="ghcr.io/example/repo:latest" run_publish "$C/state" "$C/image-identity.json" \
	ghcr.io/example/repo:v2026.12.0-cache.1 ghcr.io/example/repo:latest > "$C/out" 2> "$C/err"; then
	bad "image-identity: partial push failure unexpectedly succeeded"
else
	if grep -q "image push failed for ghcr.io/example/repo:latest; already pushed tags: ghcr.io/example/repo:v2026.12.0-cache.1" "$C/err" &&
		[ ! -e "$C/image-identity.json" ] && grep -q "v2026.12.0-cache.1" "$C/state/pushed.log"; then
		ok "image-identity: partial push failure reports already pushed tag and writes no record"
	else
		bad "image-identity: partial push failure report inaccurate: $(cat "$C/err")"
	fi
fi

# Raw-manifest/media-type/tag-mapping failures after push must not write record.
C="$II_TMP/digestcases"
mkdir -p "$C"
setup_image_state "$C/state"
printf '%s' '{"schemaVersion":2,"mediaType":"application/vnd.oci.image.manifest.v1+json","config":{"mediaType":"application/vnd.oci.image.config.v1+json","digest":"sha256:'"$H64E"'","size":2},"layers":[]}' > "$C/state/raw-ghcr.io_example_repo_latest.json"
if run_publish "$C/state" "$C/image-identity.json" \
	ghcr.io/example/repo:v2026.12.0-cache.1 ghcr.io/example/repo:latest > "$C/out" 2> "$C/err"; then
	bad "image-identity: tag pointing to different raw manifest unexpectedly succeeded"
else
	if grep -q "raw manifest verification failed for ghcr.io/example/repo:latest" "$C/err" &&
		grep -q "digest=$RAW_SHA" "$C/err" && [ ! -e "$C/image-identity.json" ]; then
		ok "image-identity: tag->digest mismatch fails after push without record"
	else
		bad "image-identity: tag digest failure report inaccurate: $(cat "$C/err")"
	fi
fi
setup_image_state "$C/state"
printf '%s' '{"mediaType":"application/vnd.oci.image.index.v1+json"}' > "$C/state/raw-manifest.json"
if run_publish "$C/state" "$C/image-identity.json" \
	ghcr.io/example/repo:v2026.12.0-cache.1 ghcr.io/example/repo:latest > "$C/out" 2> "$C/err"; then
	bad "image-identity: index media type unexpectedly accepted"
else
	if grep -q "raw manifest verification failed" "$C/err" && [ ! -e "$C/image-identity.json" ]; then
		ok "image-identity: unsupported media type fails after push without record"
	else
		bad "image-identity: media type failure report inaccurate: $(cat "$C/err")"
	fi
fi
setup_image_state "$C/state"
if FAKE_INSPECT_FAIL_TAG=ghcr.io/example/repo:latest run_publish "$C/state" "$C/image-identity.json" ghcr.io/example/repo:latest > "$C/out" 2> "$C/err"; then
	bad "image-identity: raw manifest query failure unexpectedly succeeded"
else
	if grep -q "registry raw manifest query failed for ghcr.io/example/repo:latest" "$C/err" && [ ! -e "$C/image-identity.json" ]; then
		ok "image-identity: raw manifest query failure fails after push without record"
	else
		bad "image-identity: raw manifest query failure report inaccurate: $(cat "$C/err")"
	fi
fi
setup_image_state "$C/state"
echo "sha256:$H64_2" > "$C/state/pulled-image-id"
if run_publish "$C/state" "$C/image-identity.json" ghcr.io/example/repo:latest > "$C/out" 2> "$C/err"; then
	bad "image-identity: pulled config digest mismatch unexpectedly succeeded"
else
	if grep -q "does not match local" "$C/err" && [ ! -e "$C/image-identity.json" ]; then
		ok "image-identity: pulled config digest mismatch fails without record"
	else
		bad "image-identity: pulled config digest failure report inaccurate: $(cat "$C/err")"
	fi
fi
setup_image_state "$C/state"
if FAKE_PUSH_NO_DIGEST=1 run_publish "$C/state" "$C/image-identity.json" ghcr.io/example/repo:latest > "$C/out" 2> "$C/err"; then
	bad "image-identity: missing push digest unexpectedly succeeded"
else
	if grep -q "push output missing digest" "$C/err" && [ ! -e "$C/image-identity.json" ]; then
		ok "image-identity: missing push digest fails closed after push"
	else
		bad "image-identity: missing push digest report inaccurate: $(cat "$C/err")"
	fi
fi
setup_image_state "$C/state"
if run_publish "$C/state" "$C/image-identity.json" ghcr.io/example/repo:latest ghcr.io/other/repo:latest > "$C/out" 2> "$C/err"; then
	bad "image-identity: mixed repositories unexpectedly succeeded"
else
	if [ ! -s "$C/state/pushed.log" ]; then ok "image-identity: mixed tag repositories rejected before push"; else bad "image-identity: mixed repositories pushed"; fi
fi
setup_image_state "$C/state"
if run_publish "$C/state" "$C/image-identity.json" ghcr.io/other/repo:latest > "$C/out" 2> "$C/err"; then
	bad "image-identity: tag repository mismatching local image unexpectedly succeeded"
else
	if grep -q "does not match local image repository" "$C/err" && [ ! -s "$C/state/pushed.log" ]; then
		ok "image-identity: tag repository must match local image repository before push"
	else
		bad "image-identity: local/tag repository mismatch report inaccurate: $(cat "$C/err")"
	fi
fi

# GitHub Release publication: pre-upload verification, partial failures, post-download verify.
C="$II_TMP/release"
mkdir -p "$C"
setup_image_state "$C/state"
if run_publish "$C/state" "$C/image-identity.json" ghcr.io/example/repo:latest > "$C/out" 2> "$C/err"; then :; else bad "image-identity: release fixture publish failed"; fi
write_bundle_sums "$C/image-identity.json" "$C/SHA256SUMS"
run_publish_release() {
	gh_state="$1"
	rec="$2"
	sums="$3"
	PATH="$FAKEBIN:$PATH" FAKE_GH_STATE="$gh_state" GITHUB_REPOSITORY="example/repo" \
		FAKE_GH_RELEASE_EXISTS="${FAKE_GH_RELEASE_EXISTS:-}" \
		FAKE_GH_CREATE_FAIL="${FAKE_GH_CREATE_FAIL:-}" \
		FAKE_GH_UPLOAD_FAIL="${FAKE_GH_UPLOAD_FAIL:-}" \
		FAKE_GH_DOWNLOAD_FAIL="${FAKE_GH_DOWNLOAD_FAIL:-}" \
		FAKE_GH_CORRUPT_DOWNLOAD="${FAKE_GH_CORRUPT_DOWNLOAD:-}" \
		"$ROOT/scripts/image-identity.sh" publish-release \
		--tag v2026.12.0-cache.1 --manifest "$FIX/build-manifest.json" \
		--manifest-sha256 "$FIX_MSHA" --record "$rec" \
		--binary "$FIX/cloudflared-linux-amd64" --sums "$sums"
}
GH="$C/gh-ok"
mkdir -p "$GH"
if run_publish_release "$GH" "$C/image-identity.json" "$C/SHA256SUMS" > "$C/rel.out" 2> "$C/rel.err"; then
	if [ -f "$GH/release/cloudflared-linux-amd64" ] && [ -f "$GH/release/build-manifest.json" ] &&
		[ -f "$GH/release/image-identity.json" ] && [ -f "$GH/release/SHA256SUMS" ]; then
		ok "image-identity: publish-release verifies before upload and after download"
	else
		bad "image-identity: publish-release missing release assets"
	fi
else
	bad "image-identity: publish-release success path failed: $(cat "$C/rel.err")"
fi

# Same release tag overwritten by a later run: --clobber path verifies new bundle.
C2="$II_TMP/overwrite"
mkdir -p "$C2"
setup_image_state "$C2/state"
OLD_RAW_SHA="$RAW_SHA"
printf '%s' '{"schemaVersion":2,"mediaType":"application/vnd.oci.image.manifest.v1+json","config":{"mediaType":"application/vnd.oci.image.config.v1+json","digest":"sha256:'"$H64E"'","size":2},"layers":[]}' > "$C2/state/raw-manifest.json"
C2_SHA="sha256:$(sha256sum "$C2/state/raw-manifest.json" | awk '{print $1}')"
C2_SIZE="$(wc -c < "$C2/state/raw-manifest.json" | tr -d '[:space:]')"
cat > "$C2/state/push-digests" <<EOF
ghcr.io/example/repo:v2026.12.0-cache.1|$C2_SHA
ghcr.io/example/repo:latest|$C2_SHA
EOF
cat > "$C2/state/push-sizes" <<EOF
ghcr.io/example/repo:v2026.12.0-cache.1|$C2_SIZE
ghcr.io/example/repo:latest|$C2_SIZE
EOF
if run_publish "$C2/state" "$C2/image-identity.json" \
	ghcr.io/example/repo:v2026.12.0-cache.1 ghcr.io/example/repo:latest > "$C2/out" 2> "$C2/err"; then
	write_bundle_sums "$C2/image-identity.json" "$C2/SHA256SUMS"
	if FAKE_GH_RELEASE_EXISTS=1 run_publish_release "$C/gh-ok" "$C2/image-identity.json" "$C2/SHA256SUMS" > "$C2/rel.out" 2> "$C2/rel.err" &&
		grep -q "$C2_SHA" "$C/gh-ok/release/image-identity.json" &&
		! grep -q "$OLD_RAW_SHA" "$C/gh-ok/release/image-identity.json"; then
		ok "image-identity: same release tag overwritten by later run replaces assets and verifies new digest"
	else
		bad "image-identity: release tag overwrite path failed: $(cat "$C2/rel.err")"
	fi
else
	bad "image-identity: overwrite fixture publish failed: $(cat "$C2/err")"
fi

GH="$C/gh-create-fail"
mkdir -p "$GH"
if FAKE_GH_CREATE_FAIL=1 run_publish_release "$GH" "$C/image-identity.json" "$C/SHA256SUMS" > "$C/rel.out" 2> "$C/rel.err"; then
	bad "image-identity: release create failure unexpectedly succeeded"
else
	if grep -q "GitHub Release creation failed" "$C/rel.err" &&
		grep -q "image already pushed and verified (digest=$RAW_SHA)" "$C/rel.err" &&
		grep -q "release state incomplete" "$C/rel.err"; then
		ok "image-identity: release create failure reports verified image and incomplete release"
	else
		bad "image-identity: release create failure report inaccurate: $(cat "$C/rel.err")"
	fi
fi
GH="$C/gh-upload-fail"
mkdir -p "$GH"
if FAKE_GH_RELEASE_EXISTS=1 FAKE_GH_UPLOAD_FAIL=1 run_publish_release "$GH" "$C/image-identity.json" "$C/SHA256SUMS" > "$C/rel.out" 2> "$C/rel.err"; then
	bad "image-identity: release upload failure unexpectedly succeeded"
else
	if grep -q "GitHub Release asset upload failed" "$C/rel.err" && grep -q "release state incomplete" "$C/rel.err"; then
		ok "image-identity: release upload failure reports incomplete release"
	else
		bad "image-identity: release upload failure report inaccurate: $(cat "$C/rel.err")"
	fi
fi
GH="$C/gh-corrupt-download"
mkdir -p "$GH"
if FAKE_GH_CORRUPT_DOWNLOAD=1 run_publish_release "$GH" "$C/image-identity.json" "$C/SHA256SUMS" > "$C/rel.out" 2> "$C/rel.err"; then
	bad "image-identity: corrupted downloaded assets unexpectedly succeeded"
else
	if grep -q "post-download verification failed" "$C/rel.err" && grep -q "release was created/updated" "$C/rel.err"; then
		ok "image-identity: post-download corruption fails and reports publication state"
	else
		bad "image-identity: post-download corruption report inaccurate: $(cat "$C/rel.err")"
	fi
fi
GH="$C/gh-pre-verify-fail"
mkdir -p "$GH"
printf '%s  %s\n' "$H64_1" build-manifest.json > "$C/bad-SHA256SUMS"
if run_publish_release "$GH" "$C/image-identity.json" "$C/bad-SHA256SUMS" > "$C/rel.out" 2> "$C/rel.err"; then
	bad "image-identity: corrupted bundle before upload unexpectedly succeeded"
else
	if grep -q "release bundle verification failed before upload" "$C/rel.err" && [ ! -e "$GH/release" ]; then
		ok "image-identity: release asset tampering fails before upload"
	else
		bad "image-identity: pre-upload release check failed inaccurately: $(cat "$C/rel.err")"
	fi
fi

# Static workflow identity-contract checks.
# Legacy release-image.yml was deleted; the unified pipeline.yml is the only
# active workflow and remains under the same identity/pinning contracts.
if [ ! -f "$ROOT/.github/workflows/release-image.yml" ]; then
	ok "workflows: legacy release-image.yml removed"
else
	bad "workflows: legacy release-image.yml still present"
fi
if grep -q "group: ghcr-test-push" "$ROOT/.github/workflows/pipeline.yml" && grep -q "group: ghcr-latest-push" "$ROOT/.github/workflows/pipeline.yml"; then
	ok "workflows: push concurrency groups present"
else bad "workflows: push concurrency groups missing"; fi
for wf in pipeline.yml; do
	if grep -q "image-identity.sh publish" "$ROOT/.github/workflows/$wf" && grep -q "image-identity.sh verify-bundle" "$ROOT/scripts/ci/verify-image-bundle.sh" && grep -q 'BUILD_MANIFEST_SHA256="' "$ROOT/.github/workflows/$wf" && grep -q 'BINARY_SHA256="' "$ROOT/.github/workflows/$wf"; then
		ok "workflows: $wf uses shared identity verification and new label args"
	else bad "workflows: $wf identity verification contract incomplete"; fi
done
# Supply-chain: every third-party action must be pinned to a full 40-hex SHA
# with a version comment; active pipeline checkouts must not persist credentials.
pin_ok=1
for wf in "$ROOT"/.github/workflows/*.yml; do
	while IFS= read -r line; do
		case "$line" in
			*"uses:"*) ;;
			*) continue ;;
		esac
		if ! printf '%s\n' "$line" | grep -Eq '^[[:space:]]*uses: [A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+@[0-9a-f]{40} # v[0-9]+(\.[0-9]+)*$'; then
			bad "workflow $wf uses unpinned or uncommented action: $line"
			pin_ok=0
		fi
	done < "$wf"
done
[ "$pin_ok" = 1 ] && ok "workflows: all third-party actions pinned to full commit SHA with version comments"
pipeline_checkouts="$(grep -c 'actions/checkout@' "$ROOT/.github/workflows/pipeline.yml" || true)"
pipeline_persist_false="$(grep -c 'persist-credentials: false' "$ROOT/.github/workflows/pipeline.yml" || true)"
if [ "$pipeline_checkouts" -gt 0 ] && [ "$pipeline_checkouts" = "$pipeline_persist_false" ]; then
	ok "pipeline workflow: all checkouts disable persisted credentials"
else
	bad "pipeline workflow: checkout/persist-credentials mismatch ($pipeline_checkouts vs $pipeline_persist_false)"
fi
if [ -f "$ROOT/.github/dependabot.yml" ] &&
	grep -q 'package-ecosystem: github-actions' "$ROOT/.github/dependabot.yml" &&
	grep -q 'directory: "/"' "$ROOT/.github/dependabot.yml"; then
	ok "supply chain: dependabot tracks github-actions updates"
else
	bad "supply chain: dependabot github-actions policy missing"
fi
if grep -q 'io.cloudflared-cache.binary.sha256' "$ROOT/Dockerfile" && grep -q 'io.cloudflared-cache.build.manifest.sha256' "$ROOT/Dockerfile"; then
	ok "Dockerfile: binary and manifest identity labels present"
else bad "Dockerfile: identity labels missing"; fi
if grep -q 'imagetools inspect --raw' "$ROOT/scripts/image-identity.sh" && ! grep -q '{{json .Manifest}}' "$ROOT/scripts/image-identity.sh" && ! grep -q 'verify-descriptor' "$ROOT/scripts/image-identity.sh"; then
	ok "image-identity.sh: pushes are verified via raw manifest bytes only"
else bad "image-identity.sh: descriptor/raw manifest contract not aligned"; fi
# Legacy release-image workflow gate simulation removed with the workflow.
LONG="$(printf '%065s' '' | tr ' ' '1')"
parse_tag() { "$ROOT/scripts/image-identity.sh" parse-release-tag --tag "$1"; }
if out="$(parse_tag v2026.12.0-cache.1)" &&
	printf '%s\n' "$out" | grep -q '^upstream_tag=2026.12.0$' &&
	printf '%s\n' "$out" | grep -q '^cache_rev=1$'; then
	ok "image-identity: canonical release tag parses to upstream and revision"
else
	bad "image-identity: canonical release tag parse failed"
fi
tag_ok=1
for t in v2026.12.0-cache. v2026.12.0-cache v2026.12.0-cache.1-cache.2 v2026.12.0--cache.1 v-2026.12.0-cache.1 v2026..12-cache.1 v2026.12.0-cache.01 v2026.12.0-cache.a V2026.12.0-cache.1; do
	if parse_tag "$t" >/dev/null 2>&1; then bad "image-identity: malformed release tag accepted: $t"; tag_ok=0; fi
done
LONG_UP="$(printf '%064s' '' | tr ' ' 'a')"
for t in "" "v$LONG-cache.1" "v2026.12.0-cache.$LONG" "v$LONG_UP-cache.$LONG"; do
	if parse_tag "$t" >/dev/null 2>&1; then bad "image-identity: out-of-bounds release tag accepted: $t"; tag_ok=0; fi
done
if [ "$tag_ok" = 1 ]; then ok "image-identity: malformed release tags are rejected"; fi

if [ "$fail" -ne 0 ]; then
	echo "CI helper script tests: FAILED" >&2
	exit 1
fi
echo "CI helper script tests: OK"
