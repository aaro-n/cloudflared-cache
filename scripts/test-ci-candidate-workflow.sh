#!/bin/sh
# Offline Candidate behavior tests using isolated fixture state and fakes.
set -eu
ROOT="$(cd "$(dirname "$0")/.." && pwd)"; cd "$ROOT"
# GitHub Actions injects runner GITHUB_* context and build identity env; clear them before fixtures use the same names.
unset GITHUB_SHA GITHUB_RUN_ID GITHUB_RUN_ATTEMPT GITHUB_REF GITHUB_REPOSITORY GITHUB_SERVER_URL GITHUB_OUTPUT GITHUB_ENV GITHUB_ACTOR GITHUB_WORKFLOW GITHUB_EVENT_NAME
unset IMAGE_NAME PROJECT_SOURCE PROJECT_SHA PROJECT_VERSION EXPECTED_GO_VERSION UPSTREAM_TAG UPSTREAM_COMMIT EXPECTED_UPSTREAM_COMMIT REQUIRE_EXPECTED_UPSTREAM_COMMIT UPSTREAM_LOCAL UPSTREAM_REPO RELEASE_TAG CANDIDATE_VERSION CANDIDATE_TAG CANDIDATE_VERSION_INPUT BUILD_MANIFEST_SHA256 BINARY_SHA256 CLOUDFLARED_IMAGE EXPECTED_MANIFEST_SHA256 EXPECTED_BINARY_SHA256 EXPECTED_BASE_IMAGE VERIFY_SKIP_ASSEMBLE EXPECTED_GITHUB_REF
TMP="$(mktemp -d "${TMPDIR:-/tmp}/cfc-candidate-workflow.XXXXXX")"; cleanup() { rm -rf "$TMP"; }; trap cleanup EXIT INT TERM
fail=0
ok() { printf 'ok - %s\n' "$1"; }
bad() { printf 'not ok - %s\n' "$1" >&2; fail=1; }
if [ "${CFC_SKIP_CANDIDATE_ENV_POLLUTION_TEST:-0}" != 1 ]; then
	env GITHUB_SHA="$(printf '%040s' '' | tr ' ' 9)" GITHUB_RUN_ID=424242 GITHUB_RUN_ATTEMPT=9 GITHUB_REF=refs/heads/polluted GITHUB_REPOSITORY=polluted/repo GITHUB_SERVER_URL=https://example.invalid IMAGE_NAME=ghcr.io/polluted/repo PROJECT_SOURCE=https://example.invalid/polluted PROJECT_SHA=polluted PROJECT_VERSION=9.9.9 \
		UPSTREAM_TAG=9.9.9 UPSTREAM_COMMIT=polluted EXPECTED_UPSTREAM_COMMIT=polluted REQUIRE_EXPECTED_UPSTREAM_COMMIT=1 UPSTREAM_LOCAL=/nonexistent UPSTREAM_REPO=/nonexistent RELEASE_TAG=v9.9.9-cache.9 CANDIDATE_VERSION=9.9.9-rc.9 CANDIDATE_TAG=v9.9.9-rc.9 CANDIDATE_VERSION_INPUT=9.9.9-rc.9 \
		BUILD_MANIFEST_SHA256=polluted BINARY_SHA256=polluted CLOUDFLARED_IMAGE=polluted EXPECTED_MANIFEST_SHA256=polluted EXPECTED_BINARY_SHA256=polluted EXPECTED_BASE_IMAGE=polluted EXPECTED_GO_VERSION=go9.9.9 VERIFY_SKIP_ASSEMBLE=1 EXPECTED_GITHUB_REF=refs/tags/v9.9.9 CFC_SKIP_CANDIDATE_ENV_POLLUTION_TEST=1 sh "$0" >/dev/null 2>&1 && ok "candidate harness: inherited runner CI environment isolated" || bad "candidate harness: inherited runner CI environment leaked into fixture"
fi
CW="$ROOT/.github/workflows/pipeline.yml"
job_block() {
	awk -v job="$1" '
		/^jobs:/ { in_jobs=1; next } in_jobs && $0 == "  " job ":" { p=1; next }
		p && /^  [^[:space:]]/ { exit }
		p { print }
	' "$2"
}
extract_job_step_full() {
	awk -v job="$1" -v want="$2" '
		/^jobs:/ { in_jobs=1; next } in_jobs && $0 == "  " job ":" { injob=1; next }
		injob && /^  [^[:space:]]/ { exit }
		injob && /^      - name: / {
			if (cap) exit
			name=$0
			sub(/^      - name: /, "", name)
			on=(name==want)
			if (on) cap=1
			next
		}
		injob && cap { print }
	' "$3"
}
extract_job_run() {
	extract_job_step_full "$1" "$2" "$3" | awk '
		$0 == "        run: |" { r=1; next }
		r && /^          / { sub(/^          /, "", $0); print; next }
		r && /^[[:space:]]*$/ { print; next }
		!r && /^        run: / { sub(/^        run: /, "", $0); print; exit }
	'
}
# --- Candidate behavior: order, fail-closed gates and conflict protection ---
CAND="$TMP/candflow"
mkdir -p "$CAND/bin" "$CAND/work/scripts" "$CAND/work/scripts/ci" "$CAND/runner" "$CAND/state" "$CAND/steps"
cp "$ROOT/scripts/project-version.sh" "$CAND/work/scripts/project-version.sh"
cp "$ROOT/scripts/ci/verify-build-identity.sh" "$CAND/work/scripts/ci/verify-build-identity.sh"
cp "$ROOT/scripts/ci/verify-image-bundle.sh" "$CAND/work/scripts/ci/verify-image-bundle.sh"
chmod +x "$CAND/work/scripts/ci/verify-build-identity.sh" "$CAND/work/scripts/ci/verify-image-bundle.sh"
printf '0.1.0' > "$CAND/work/VERSION"
MANIFEST_COMMIT="$(printf '%040s' '' | tr ' ' a)"
BASE_DIGEST="$(printf '%064s' '' | tr ' ' b)"
BASE_IMAGE="cloudflare/cloudflared@sha256:$BASE_DIGEST"
RUN_ID="9001"
RUN_ATTEMPT="2"
BUILD_ID="$RUN_ID-$RUN_ATTEMPT"
printf 'candidate-binary-content' > "$CAND/work/cloudflared-linux-amd64"
printf '{"record_version":"image-identity-record-v2"}\n' > "$CAND/work/image-identity.json"
cat > "$CAND/work/build-manifest.json" <<EOF
{
  "project": {"repository": "example/repo", "commit": "$MANIFEST_COMMIT"},
  "run_id": "$RUN_ID",
  "build_id": "$BUILD_ID"
}
EOF
MANIFEST_SHA="$(sha256sum "$CAND/work/build-manifest.json" | awk '{print $1}')"
BINARY_SHA="$(sha256sum "$CAND/work/cloudflared-linux-amd64" | awk '{print $1}')"
cat > "$CAND/identity.env" <<EOF
CLOUDFLARED_IMAGE=$BASE_IMAGE
PROJECT_VERSION=0.1.0
BINARY_SHA256=$BINARY_SHA
PROJECT_SHA=$MANIFEST_COMMIT
UPSTREAM_TAG=2026.12.2
UPSTREAM_SHA=73fc76dfd2d2af8e9714d0b31fbb81b95e4f40df
PROJECT_SOURCE=https://github.com/example/repo
BUILD_MANIFEST_SHA256=$MANIFEST_SHA
BINARY_NAME=cloudflared-linux-amd64
VERSION=2026.12.2
EOF
sed 's#^CLOUDFLARED_IMAGE=.*#CLOUDFLARED_IMAGE=cloudflare/cloudflared@sha256:'"$(printf '%064s' '' | tr ' ' c)'"'#' "$CAND/identity.env" > "$CAND/identity-badbase.env"
sed 's#^PROJECT_VERSION=.*#PROJECT_VERSION=0.2.0#' "$CAND/identity.env" > "$CAND/identity-badversion.env"
cat > "$CAND/bin/go" <<'FAKE_GO'
#!/bin/sh
set -eu
printf 'go %s\n' "$*" >> "$FAKE_LOG/go.log"
cmd=""
for a in "$@"; do
	case "$a" in verify-binary|build-env) cmd="$a" ;; esac
done
case "$cmd" in
	verify-binary) exit "${FAKE_GO_VERIFY_RC:-0}" ;;
	build-env)
		[ -n "${FAKE_IDENTITY_ENV:-}" ] || exit 1
		cat "$FAKE_IDENTITY_ENV"
		;;
	*) exit 1 ;;
esac
FAKE_GO
cat > "$CAND/bin/git" <<'FAKE_GIT'
#!/bin/sh
set -eu
printf 'git %s\n' "$*" >> "$FAKE_LOG/git.log"
case "${1:-}" in
	rev-parse)
		if [ "${2:-}" = "HEAD" ]; then
			[ "${FAKE_GIT_REV_RC:-0}" = 0 ] || exit "$FAKE_GIT_REV_RC"
			printf '%s\n' "${FAKE_HEAD:?}"
			exit 0
		fi
		exit 1 ;;
	ls-remote)
		[ "${FAKE_GIT_LS_RC:-0}" = 0 ] || { echo "git ls-remote failed" >&2; exit "$FAKE_GIT_LS_RC"; }
		printf '%s' "${FAKE_LS_REMOTE:-}"
		exit 0 ;;
	*) exit 1 ;;
esac
FAKE_GIT
cat > "$CAND/bin/gh" <<'FAKE_GH'
#!/bin/sh
set -eu
printf 'gh %s\n' "$*" >> "$FAKE_LOG/gh.log"
case "${1:-}" in
	api)
		[ "${FAKE_GH_API_RC:-0}" = 0 ] || { echo "gh api failed" >&2; exit "$FAKE_GH_API_RC"; }
		printf '%s\n' "${FAKE_RELEASE_TAGS:-}"
		;;
	release)
		if [ "${2:-}" = "create" ]; then
			printf 'release-create %s\n' "$*" >> "$FAKE_LOG/gh-release-create.log"
			[ "${FAKE_GH_CREATE_RC:-0}" = 0 ] || { echo "gh release create failed" >&2; exit "$FAKE_GH_CREATE_RC"; }
		fi ;;
	*) exit 1 ;;
esac
FAKE_GH
cat > "$CAND/bin/docker" <<'FAKE_DOCKER'
#!/bin/sh
set -eu
printf 'docker %s\n' "$*" >> "$FAKE_LOG/docker.log"
case "${1:-}" in
	buildx)
		if [ "${FAKE_INSPECT_RC:-1}" = 0 ]; then
			printf '{}\n'
			exit 0
		fi
		printf '%s\n' "${FAKE_INSPECT_ERR:-manifest unknown}" >&2
		exit "${FAKE_INSPECT_RC:-1}" ;;
	login|build|push) exit "${FAKE_DOCKER_WRITE_RC:-0}" ;;
	*) exit 1 ;;
esac
FAKE_DOCKER
cat > "$CAND/runner/candidaterecord" <<'FAKE_REC'
#!/bin/sh
set -eu
printf 'candidaterecord %s\n' "$*" >> "$FAKE_LOG/candidaterecord.log"
case "${1:-}" in
	create)
		[ "${FAKE_RECORD_CREATE_RC:-0}" = 0 ] || exit "$FAKE_RECORD_CREATE_RC"
		out=""; prev=""
		for a in "$@"; do
			if [ "$prev" = "-out" ]; then out="$a"; fi
			prev="$a"
		done
		[ -z "$out" ] || printf '{}\n' > "$out"
		;;
	verify)
		[ "${FAKE_RECORD_VERIFY_RC:-0}" = 0 ] || exit "$FAKE_RECORD_VERIFY_RC"
		out="${FAKE_RECORD_VERIFY_OUT:-}"
		[ -n "$out" ] || out='{"record_valid":true,"assets_verified":true}'
		printf '%s\n' "$out"
		;;
	*) exit 1 ;;
esac
FAKE_REC
cat > "$CAND/work/scripts/image-identity.sh" <<'FAKE_II'
#!/bin/sh
set -eu
printf 'image-identity %s\n' "$*" >> "$FAKE_LOG/image-identity.log"
case "${1:-}" in
	publish)
		[ "${FAKE_PUBLISH_RC:-0}" = 0 ] || { echo "publish failed" >&2; exit "$FAKE_PUBLISH_RC"; }
		dig="${FAKE_PUBLISH_DIGEST:-sha256:1111111111111111111111111111111111111111111111111111111111111111}"
		printf 'image_digest=%s\n' "$dig" ;;
	verify-bundle) exit "${FAKE_BUNDLE_RC:-0}" ;;
	*) exit 1 ;;
esac
FAKE_II
cat > "$CAND/work/scripts/verify.sh" <<'FAKE_VERIFY'
#!/bin/sh
set -eu
printf 'verify %s\n' "$*" >> "$FAKE_LOG/verify.log"
exit "${FAKE_VERIFY_RC:-0}"
FAKE_VERIFY
chmod +x "$CAND/bin/go" "$CAND/bin/git" "$CAND/bin/gh" "$CAND/bin/docker" "$CAND/runner/candidaterecord" "$CAND/work/scripts/image-identity.sh" "$CAND/work/scripts/project-version.sh" "$CAND/work/scripts/verify.sh"
CAND_STEP_VERIFY_GATE="$CAND/steps/verify-gate.sh"
CAND_STEP_VALIDATE="$CAND/steps/validate-version.sh"
CAND_STEP_IDENTITY="$CAND/steps/verify-downloaded.sh"
CAND_STEP_TAGCHECK="$CAND/steps/check-tag-release.sh"
CAND_STEP_OCICHECK="$CAND/steps/check-oci.sh"
CAND_STEP_PUBLISH="$CAND/steps/publish.sh"
CAND_STEP_BUNDLE="$CAND/steps/bundle.sh"
CAND_STEP_RECORD="$CAND/steps/record.sh"
CAND_STEP_PRERELEASE="$CAND/steps/prerelease.sh"
extract_job_run verify "Assemble, verify, and gate" "$CW" > "$CAND_STEP_VERIFY_GATE"
extract_job_run verify "Validate candidate version" "$CW" > "$CAND_STEP_VALIDATE"
extract_job_run candidate "Verify downloaded build identity" "$CW" > "$CAND_STEP_IDENTITY"
extract_job_run candidate "Check candidate Git tag and Pre-release do not exist" "$CW" > "$CAND_STEP_TAGCHECK"
extract_job_run candidate "Check candidate OCI tag does not exist" "$CW" > "$CAND_STEP_OCICHECK"
extract_job_run candidate "Publish candidate image and record identity" "$CW" > "$CAND_STEP_PUBLISH"
extract_job_run candidate "Verify candidate image identity bundle" "$CW" > "$CAND_STEP_BUNDLE"
extract_job_run candidate "Create verified candidate record" "$CW" > "$CAND_STEP_RECORD"
extract_job_run candidate "Create candidate Pre-release with verified assets" "$CW" > "$CAND_STEP_PRERELEASE"
for cand_step in "$CAND_STEP_VERIFY_GATE" "$CAND_STEP_VALIDATE" "$CAND_STEP_IDENTITY" "$CAND_STEP_TAGCHECK" "$CAND_STEP_OCICHECK" "$CAND_STEP_PUBLISH" "$CAND_STEP_BUNDLE" "$CAND_STEP_RECORD" "$CAND_STEP_PRERELEASE"; do
	[ -s "$cand_step" ] || bad "candidate behavior: extracted step is empty: $cand_step"
done
cand_reset() {
	rm -rf "$CAND/state"
	mkdir -p "$CAND/state" "$CAND/runner"
	: > "$CAND/github_output"
	: > "$CAND/github_env"
	rm -f "$CAND/work/candidate-record-v2.json" "$CAND/work/SHA256SUMS"
}
cand_no_formal_writes() {
	if grep -REq 'update-latest|retag-formal|publish-release|release create v0\.1\.0([[:space:]]|$)|:latest|git tag ' "$CAND/state" 2>/dev/null; then
		return 1
	fi
	return 0
}
cand_no_publish_calls() {
	if [ -s "$CAND/state/image-identity.log" ] || [ -s "$CAND/state/candidaterecord.log" ] || [ -s "$CAND/state/gh-release-create.log" ]; then
		return 1
	fi
	if [ -s "$CAND/state/docker.log" ] && grep -Eq 'push|buildx build' "$CAND/state/docker.log"; then
		return 1
	fi
	cand_no_formal_writes
}
cand_no_release_writes() {
	if [ -s "$CAND/state/candidaterecord.log" ] || [ -s "$CAND/state/gh-release-create.log" ]; then
		return 1
	fi
	cand_no_formal_writes
}
cand_env_or() { v="$(awk -v k="$1=" 'index($0,k)==1{v=substr($0,length(k)+1)} END{printf "%s",v}' "$CAND/github_env" 2>/dev/null || true)"; printf '%s' "${v:-$2}"; }
cand_run_step() {
	CAND_STEP="$1"
	( cd "$CAND/work" && env \
		PATH="$CAND/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin" \
		FAKE_LOG="$CAND/state" \
		GITHUB_OUTPUT="$CAND/github_output" \
		GITHUB_ENV="$CAND/github_env" \
		RUNNER_TEMP="$CAND/runner" \
		GITHUB_REPOSITORY="${GITHUB_REPOSITORY:-example/repo}" \
		GITHUB_SERVER_URL="https://github.com" \
		GITHUB_RUN_ID="${GITHUB_RUN_ID:-$RUN_ID}" \
		GITHUB_RUN_ATTEMPT="${GITHUB_RUN_ATTEMPT:-$RUN_ATTEMPT}" \
		GITHUB_REF="${GITHUB_REF-refs/heads/main}" \
		EXPECTED_GITHUB_REF="${EXPECTED_GITHUB_REF-refs/heads/main}" \
		RELEASE_TAG="${RELEASE_TAG-}" \
		GITHUB_SHA="${GITHUB_SHA-$MANIFEST_COMMIT}" \
		UPSTREAM_TAG="$(cand_env_or UPSTREAM_TAG "${UPSTREAM_TAG:-2026.12.2}")" \
		CANDIDATE_VERSION="$(cand_env_or CANDIDATE_VERSION "${CANDIDATE_VERSION:-0.1.0-rc.1}")" \
		CANDIDATE_TAG="$(cand_env_or CANDIDATE_TAG "${CANDIDATE_TAG:-v0.1.0-rc.1}")" \
		CANDIDATE_VERSION_INPUT="${CANDIDATE_VERSION_INPUT:-}" \
		IMAGE_NAME="$(cand_env_or IMAGE_NAME "${IMAGE_NAME:-ghcr.io/example/repo}")" \
		PROJECT_SOURCE="$(cand_env_or PROJECT_SOURCE "${PROJECT_SOURCE:-https://github.com/example/repo}")" \
		PROJECT_SHA="$(cand_env_or PROJECT_SHA "${PROJECT_SHA:-$MANIFEST_COMMIT}")" \
		PROJECT_VERSION="$(cand_env_or PROJECT_VERSION "${PROJECT_VERSION:-0.1.0}")" \
		BUILD_MANIFEST_SHA256="$(cand_env_or BUILD_MANIFEST_SHA256 "${BUILD_MANIFEST_SHA256:-$MANIFEST_SHA}")" \
		BINARY_SHA256="$(cand_env_or BINARY_SHA256 "${BINARY_SHA256:-$BINARY_SHA}")" \
		CLOUDFLARED_IMAGE="$(cand_env_or CLOUDFLARED_IMAGE "${CLOUDFLARED_IMAGE:-$BASE_IMAGE}")" \
		EXPECTED_MANIFEST_SHA256="${EXPECTED_MANIFEST_SHA256:-$MANIFEST_SHA}" \
		EXPECTED_BINARY_SHA256="${EXPECTED_BINARY_SHA256:-$BINARY_SHA}" \
		EXPECTED_BASE_IMAGE="${EXPECTED_BASE_IMAGE:-$BASE_IMAGE}" \
		FAKE_HEAD="${FAKE_HEAD:-$MANIFEST_COMMIT}" \
		FAKE_GIT_REV_RC="${FAKE_GIT_REV_RC:-0}" \
		FAKE_GIT_LS_RC="${FAKE_GIT_LS_RC:-0}" \
		FAKE_LS_REMOTE="${FAKE_LS_REMOTE:-}" \
		FAKE_GH_API_RC="${FAKE_GH_API_RC:-0}" \
		FAKE_RELEASE_TAGS="${FAKE_RELEASE_TAGS:-}" \
		FAKE_GH_CREATE_RC="${FAKE_GH_CREATE_RC:-0}" \
		FAKE_INSPECT_RC="${FAKE_INSPECT_RC:-1}" \
		FAKE_INSPECT_ERR="${FAKE_INSPECT_ERR:-manifest unknown}" \
		FAKE_DOCKER_WRITE_RC="${FAKE_DOCKER_WRITE_RC:-0}" \
		FAKE_GO_VERIFY_RC="${FAKE_GO_VERIFY_RC:-0}" \
		FAKE_IDENTITY_ENV="${FAKE_IDENTITY_ENV:-$CAND/identity.env}" \
		FAKE_RECORD_CREATE_RC="${FAKE_RECORD_CREATE_RC:-0}" \
		FAKE_RECORD_VERIFY_RC="${FAKE_RECORD_VERIFY_RC:-0}" \
		FAKE_RECORD_VERIFY_OUT="${FAKE_RECORD_VERIFY_OUT:-}" \
		FAKE_PUBLISH_RC="${FAKE_PUBLISH_RC:-0}" \
		FAKE_PUBLISH_DIGEST="${FAKE_PUBLISH_DIGEST:-sha256:1111111111111111111111111111111111111111111111111111111111111111}" \
		FAKE_BUNDLE_RC="${FAKE_BUNDLE_RC:-0}" \
		FAKE_VERIFY_RC="${FAKE_VERIFY_RC:-0}" \
		bash "$CAND_STEP" )
}
cand_run_chain() {
	for cand_next in "$@"; do
		cand_run_step "$cand_next" || return 1
	done
}
# Job and step order: candidate needs verify; verification before writes; record before Pre-release.
cand_block="$(job_block candidate "$CW")"
cand_order_ok=1
cand_prev=0
for name in "Download candidate build" "Make binary executable" "Verify downloaded build identity" "Check candidate Git tag and Pre-release do not exist" "Log in to GHCR" "Check candidate OCI tag does not exist" "Build local candidate image" "Publish candidate image and record identity" "Verify candidate image identity bundle" "Create verified candidate record" "Create candidate Pre-release with verified assets"; do
	line="$(awk -v want="$name" '
		/^  candidate:$/ { inc=1; next }
		inc && /^  [^[:space:]]/ { exit }
		inc && /^      - name: / { n=$0; sub(/^      - name: /, "", n); if (n==want) { print NR; exit } }
	' "$CW")"
	if [ -z "$line" ] || [ "$line" -le "$cand_prev" ]; then cand_order_ok=0; fi
	if [ -n "$line" ]; then cand_prev="$line"; fi
done
if printf '%s\n' "$cand_block" | grep -q '^    needs: \[precheck, verify, ai-gate\]$' && [ "$cand_order_ok" = 1 ]; then
	ok "candidate order: needs verify, artifact verification before OCI login/publish, publish/digest before record, record verification before Pre-release"
else
	bad "candidate order: job/step gate order is not fail-closed"
fi
cand_bad_if="$(printf '%s\n' "$cand_block" | grep -E '^        if:' | grep -v 'steps.publish.outputs.image_digest != ' || true)"
if [ -z "$cand_bad_if" ]; then
	ok "candidate order: no step condition can bypass failure short-circuit"
else
	bad "candidate order: unexpected step condition: $cand_bad_if"
fi
cand_continue="$(printf '%s\n' "$cand_block" | grep -n 'continue-on-error' || true)"
if [ -z "$cand_continue" ]; then
	ok "candidate order: no continue-on-error can mask a failed verify dependency"
else
	bad "candidate order: continue-on-error can mask failures: $cand_continue"
fi
verify_order_ok=1
verify_prev=0
for name in "Validate candidate version" "Use fixed precheck upstream snapshot" "Assemble upstream snapshot" "Assemble, verify, and gate" "Write build input manifest (pending)" "Build linux/amd64 binary" "Upload candidate build"; do
	line="$(awk -v want="$name" '
		/^  verify:$/ { inv=1; next }
		inv && /^  [^[:space:]]/ { exit }
		inv && /^      - name: / { n=$0; sub(/^      - name: /, "", n); if (n==want) { print NR; exit } }
	' "$CW")"
	if [ -z "$line" ] || [ "$line" -le "$verify_prev" ]; then verify_order_ok=0; fi
	[ -z "$line" ] || verify_prev="$line"
done
verify_block="$(job_block verify "$CW")"
if [ "$verify_order_ok" = 1 ] && ! printf '%s\n' "$verify_block" | grep -q 'continue-on-error'; then
	ok "candidate order: main-only validation precedes upstream build, binary build and artifact upload"
else
	bad "candidate order: main-only validation is not before build/upload or can be bypassed"
fi
# Validate candidate version step: exact format and length limit.
cand_reset
if ( FAKE_VERIFY_RC=1 cand_run_step "$CAND_STEP_VERIFY_GATE" && cand_run_chain "$CAND_STEP_IDENTITY" "$CAND_STEP_PUBLISH" "$CAND_STEP_PRERELEASE" ) >/dev/null 2>&1; then
	bad "candidate gate: failing verify gate allowed candidate publish chain"
elif ! cand_no_publish_calls; then
	bad "candidate gate: failing verify gate reached publish/prerelease"
else
	ok "candidate gate: failing verify step short-circuits candidate publish chain"
fi
cand_reset
if ( CANDIDATE_VERSION_INPUT="0.1.0-rc.1" GITHUB_REF=refs/tags/v0.1.0 RELEASE_TAG=v0.1.0 cand_run_step "$CAND_STEP_VALIDATE" ) >/dev/null 2>&1 &&
	grep -Fq 'CANDIDATE_TAG=v0.1.0-rc.1' "$CAND/github_env" &&
	grep -Fq 'candidate_version=0.1.0-rc.1' "$CAND/github_output"; then
	ok "candidate validate: valid candidate_version accepted and tag derived"
else
	bad "candidate validate: valid candidate_version rejected"
fi
cand_reset
if ( CANDIDATE_VERSION_INPUT="0.1.0-rc.7" GITHUB_REF=refs/tags/v0.1.0 RELEASE_TAG=v0.1.0 EXPECTED_GITHUB_REF=refs/tags/v0.1.0 cand_run_chain "$CAND_STEP_VALIDATE" "$CAND_STEP_IDENTITY" "$CAND_STEP_PUBLISH" "$CAND_STEP_PRERELEASE" ) >/dev/null 2>"$CAND/err" &&
	grep -Fq -- '--tag ghcr.io/example/repo:v0.1.0-rc.7' "$CAND/state/image-identity.log" &&
	grep -Fq 'release create v0.1.0-rc.7' "$CAND/state/gh-release-create.log"; then
	ok "candidate env: custom candidate version propagates through GITHUB_ENV to publish and Pre-release"
else
	bad "candidate env: GITHUB_ENV propagation missing: $(cat "$CAND/err")"
fi
long_ok="0.1.0-rc.$(awk 'BEGIN{for(i=0;i<118;i++) printf "9"}')"
long_bad="0.1.0-rc.$(awk 'BEGIN{for(i=0;i<119;i++) printf "9"}')"
cand_reset
if ( CANDIDATE_VERSION_INPUT="$long_ok" GITHUB_REF=refs/tags/v0.1.0 RELEASE_TAG=v0.1.0 cand_run_step "$CAND_STEP_VALIDATE" ) >/dev/null 2>&1; then
	ok "candidate validate: 127-character candidate_version accepted"
else
	bad "candidate validate: 127-character candidate_version rejected"
fi
cand_reset
if ( CANDIDATE_VERSION_INPUT="$long_bad" GITHUB_REF=refs/tags/v0.1.0 RELEASE_TAG=v0.1.0 cand_run_step "$CAND_STEP_VALIDATE" ) >/dev/null 2>&1; then
	bad "candidate validate: oversized candidate_version accepted"
elif cand_no_publish_calls; then
	ok "candidate validate: oversized candidate_version fails closed"
else
	bad "candidate validate: oversized candidate_version reached side effects"
fi
cand_badver_fail=0
for badver in '0.1.0-rc.0' '0.1.0-rc.01' '0.1.0-rc.x' '0.2.0-rc.1' '0.1.0'; do
	cand_reset
	if ( CANDIDATE_VERSION_INPUT="$badver" GITHUB_REF=refs/tags/v0.1.0 RELEASE_TAG=v0.1.0 cand_run_step "$CAND_STEP_VALIDATE" ) >/dev/null 2>&1; then
		bad "candidate validate: invalid candidate_version accepted: $badver"
		cand_badver_fail=1
	elif ! cand_no_publish_calls; then
		bad "candidate validate: invalid candidate_version reached side effects: $badver"
		cand_badver_fail=1
	fi
done
[ "$cand_badver_fail" = 0 ] && ok "candidate validate: invalid candidate versions fail closed"
# Candidate release dispatch guard: release tag ref, release tag name, sha and checkout must match before side effects.
CAND_BAD_SHA="$(printf '%040s' '' | tr ' ' b)"
cand_ref_ok=1
for badref in 'refs/heads/feature/test' 'refs/heads/main' '' 'main' 'refs/tags/v0.2.0'; do cand_reset
	if ( CANDIDATE_VERSION_INPUT="0.1.0-rc.1" GITHUB_REF="$badref" RELEASE_TAG=v0.1.0 EXPECTED_GITHUB_REF=refs/tags/v0.1.0 cand_run_chain "$CAND_STEP_VALIDATE" "$CAND_STEP_IDENTITY" "$CAND_STEP_PUBLISH" "$CAND_STEP_PRERELEASE" ) >/dev/null 2>&1; then
		bad "candidate ref guard: non-release-tag ref accepted: '$badref'"; cand_ref_ok=0
	elif ! cand_no_publish_calls; then
		bad "candidate ref guard: non-release-tag ref reached publish/prerelease: '$badref'"; cand_ref_ok=0
	fi
done
[ "$cand_ref_ok" = 1 ] && ok "candidate ref guard: only refs/tags/v<project.version> accepted before side effects"
cand_reltag_ok=1
for badreltag in '' 'v0.1.0-rc.1' 'v0.2.0'; do cand_reset
	if ( CANDIDATE_VERSION_INPUT="0.1.0-rc.1" GITHUB_REF=refs/tags/v0.1.0 RELEASE_TAG="$badreltag" EXPECTED_GITHUB_REF=refs/tags/v0.1.0 cand_run_step "$CAND_STEP_VALIDATE" ) >/dev/null 2>&1; then bad "candidate ref guard: release tag mismatch accepted: '$badreltag'"; cand_reltag_ok=0; fi
done
[ "$cand_reltag_ok" = 1 ] && ok "candidate ref guard: release event tag must match v<project.version>"
cand_sha_ok=1
for badsha in '' 'abc' 'ABCDEF0123456789ABCDEF0123456789ABCDEF01'; do cand_reset
	if ( CANDIDATE_VERSION_INPUT="0.1.0-rc.1" GITHUB_REF=refs/tags/v0.1.0 RELEASE_TAG=v0.1.0 EXPECTED_GITHUB_REF=refs/tags/v0.1.0 GITHUB_SHA="$badsha" cand_run_chain "$CAND_STEP_VALIDATE" "$CAND_STEP_IDENTITY" "$CAND_STEP_PUBLISH" "$CAND_STEP_PRERELEASE" ) >/dev/null 2>&1; then
		bad "candidate sha guard: invalid GITHUB_SHA accepted: '$badsha'"; cand_sha_ok=0
	elif ! cand_no_publish_calls; then
		bad "candidate sha guard: invalid GITHUB_SHA reached publish/prerelease: '$badsha'"; cand_sha_ok=0
	fi
done
[ "$cand_sha_ok" = 1 ] && ok "candidate sha guard: missing or malformed GITHUB_SHA fails closed"
cand_reset
if ( CANDIDATE_VERSION_INPUT="0.1.0-rc.1" GITHUB_REF=refs/tags/v0.1.0 RELEASE_TAG=v0.1.0 EXPECTED_GITHUB_REF=refs/tags/v0.1.0 GITHUB_SHA="$CAND_BAD_SHA" cand_run_chain "$CAND_STEP_VALIDATE" "$CAND_STEP_IDENTITY" "$CAND_STEP_PUBLISH" "$CAND_STEP_PRERELEASE" ) >/dev/null 2>&1; then
	bad "candidate ref guard: checkout/GITHUB_SHA mismatch accepted"
elif ! cand_no_publish_calls; then
	bad "candidate ref guard: checkout/GITHUB_SHA mismatch reached publish/prerelease"
else
	ok "candidate ref guard: checkout commit must match dispatched GITHUB_SHA"
fi
cand_reset
if ( CANDIDATE_VERSION_INPUT="0.1.0-rc.1" GITHUB_REF=refs/tags/v0.1.0 RELEASE_TAG=v0.1.0 EXPECTED_GITHUB_REF=refs/tags/v0.1.0 FAKE_GIT_REV_RC=1 cand_run_chain "$CAND_STEP_VALIDATE" "$CAND_STEP_IDENTITY" "$CAND_STEP_PUBLISH" "$CAND_STEP_PRERELEASE" ) >/dev/null 2>&1; then
	bad "candidate ref guard: git rev-parse failure accepted"
elif ! cand_no_publish_calls; then
	bad "candidate ref guard: git rev-parse failure reached publish/prerelease"
else
	ok "candidate ref guard: checkout resolution failure fails closed"
fi
cand_reset
if ( GITHUB_REF="refs/heads/feature/test" EXPECTED_GITHUB_REF=refs/tags/v0.1.0 cand_run_chain "$CAND_STEP_IDENTITY" "$CAND_STEP_PUBLISH" "$CAND_STEP_PRERELEASE" ) >/dev/null 2>&1; then
	bad "candidate identity guard: mismatched ref candidate job accepted"
elif ! cand_no_publish_calls; then
	bad "candidate identity guard: mismatched ref candidate job reached publish/prerelease"
else
	ok "candidate identity guard: candidate job independently rejects mismatched refs"
fi
# Verify downloaded build identity: success and fail-closed identity checks.
cand_reset
if cand_run_step "$CAND_STEP_IDENTITY" >/dev/null 2>"$CAND/err" &&
	grep -Fq 'IMAGE_NAME=ghcr.io/example/repo' "$CAND/github_env" &&
	grep -Fq 'PROJECT_SHA=' "$CAND/github_env"; then
	ok "candidate identity: downloaded manifest/binary/build identity accepted"
else
	bad "candidate identity: valid downloaded build rejected: $(cat "$CAND/err")"
fi
cand_reset
cp "$CAND/work/build-manifest.json" "$CAND/build-manifest.saved"
sed 's#"repository": "example/repo"#"repository": "other/repo"#' "$CAND/work/build-manifest.json" > "$CAND/work/build-manifest.tmp"
mv "$CAND/work/build-manifest.tmp" "$CAND/work/build-manifest.json"
BAD_REPO_MANIFEST_SHA="$(sha256sum "$CAND/work/build-manifest.json" | awk '{print $1}')"
if ( EXPECTED_MANIFEST_SHA256="$BAD_REPO_MANIFEST_SHA" cand_run_chain "$CAND_STEP_IDENTITY" "$CAND_STEP_PUBLISH" "$CAND_STEP_PRERELEASE" ) >/dev/null 2>&1; then
	bad "candidate identity: manifest project.repository mismatch accepted"
elif ! cand_no_publish_calls; then
	bad "candidate identity: manifest project.repository mismatch reached publish/prerelease"
else
	ok "candidate identity: manifest project.repository binding fails closed"
fi
mv "$CAND/build-manifest.saved" "$CAND/work/build-manifest.json"
cand_reset
cp "$CAND/work/build-manifest.json" "$CAND/build-manifest.saved"
sed 's#"repository": "example/repo"#"repository": "Other/Repo"#' "$CAND/work/build-manifest.json" > "$CAND/work/build-manifest.tmp"
mv "$CAND/work/build-manifest.tmp" "$CAND/work/build-manifest.json"
OTHER_SHA="$(sha256sum "$CAND/work/build-manifest.json" | awk '{print $1}')"
sed 's#^BUILD_MANIFEST_SHA256=.*#BUILD_MANIFEST_SHA256='"$OTHER_SHA"'#; s#^PROJECT_SOURCE=.*#PROJECT_SOURCE=https://github.com/Other/Repo#' "$CAND/identity.env" > "$CAND/identity-other.env"
if ( GITHUB_REPOSITORY="other/repo" PROJECT_SOURCE="https://github.com/Other/Repo" EXPECTED_MANIFEST_SHA256="$OTHER_SHA" BUILD_MANIFEST_SHA256="$OTHER_SHA" FAKE_IDENTITY_ENV="$CAND/identity-other.env" cand_run_chain "$CAND_STEP_IDENTITY" "$CAND_STEP_PUBLISH" ) >/dev/null 2>"$CAND/err" &&
	grep -Fq 'IMAGE_NAME=ghcr.io/other/repo' "$CAND/github_env" &&
	grep -Fq -- '--local-image ghcr.io/other/repo:v0.1.0-rc.1' "$CAND/state/image-identity.log"; then
	ok "candidate env: normalized manifest repository propagates IMAGE_NAME to OCI publish"
else
	bad "candidate env: IMAGE_NAME propagation or repository normalization failed: $(cat "$CAND/err")"
fi
mv "$CAND/build-manifest.saved" "$CAND/work/build-manifest.json"
cand_reset
if ( EXPECTED_MANIFEST_SHA256="$(printf '%064s' '' | tr ' ' 0)" && cand_run_step "$CAND_STEP_IDENTITY" && cand_run_step "$CAND_STEP_PUBLISH" && cand_run_step "$CAND_STEP_PRERELEASE" ) >/dev/null 2>"$CAND/err"; then
	bad "candidate identity: manifest SHA mismatch accepted"
else
	if [ ! -s "$CAND/state/gh-release-create.log" ] && ! grep -q 'push' "$CAND/state/docker.log" 2>/dev/null && cand_no_formal_writes; then
		ok "candidate identity: manifest SHA mismatch fails before Registry/Pre-release writes"
	else
		bad "candidate identity: manifest SHA mismatch produced remote writes"
	fi
fi
cand_reset
if ( EXPECTED_BINARY_SHA256="$(printf '%064s' '' | tr ' ' 0)" && cand_run_chain "$CAND_STEP_IDENTITY" "$CAND_STEP_PUBLISH" "$CAND_STEP_BUNDLE" "$CAND_STEP_RECORD" "$CAND_STEP_PRERELEASE" ) >/dev/null 2>&1; then
	bad "candidate identity: binary SHA mismatch accepted"
else
	if [ ! -s "$CAND/state/go.log" ] && [ ! -s "$CAND/state/image-identity.log" ] && [ ! -s "$CAND/state/candidaterecord.log" ] && [ ! -s "$CAND/state/gh-release-create.log" ] && cand_no_formal_writes; then
		ok "candidate identity: binary SHA mismatch fails before imageidentity/Registry/record writes"
	else
		bad "candidate identity: binary SHA mismatch reached subsequent writes"
	fi
fi
cand_reset
if ( FAKE_HEAD="$(printf '%040s' '' | tr ' ' f)" GITHUB_SHA="$(printf '%040s' '' | tr ' ' f)" && cand_run_chain "$CAND_STEP_IDENTITY" "$CAND_STEP_PUBLISH" "$CAND_STEP_RECORD" "$CAND_STEP_PRERELEASE" ) >/dev/null 2>&1; then
	bad "candidate identity: project commit mismatch accepted"
else
	if [ ! -s "$CAND/state/go.log" ] && [ ! -s "$CAND/state/image-identity.log" ] && [ ! -s "$CAND/state/gh-release-create.log" ] && cand_no_formal_writes; then
		ok "candidate identity: manifest project.commit mismatch fails before imageidentity/Registry/record writes"
	else
		bad "candidate identity: project commit mismatch reached imageidentity/Registry/record"
	fi
fi
cand_reset
if ( GITHUB_SHA="$(printf '%040s' '' | tr ' ' f)" && cand_run_chain "$CAND_STEP_IDENTITY" "$CAND_STEP_PUBLISH" "$CAND_STEP_PRERELEASE" ) >/dev/null 2>&1; then
	bad "candidate identity: GitHub checkout/sha mismatch accepted"
else
	if [ ! -s "$CAND/state/go.log" ] && [ ! -s "$CAND/state/gh-release-create.log" ] && cand_no_formal_writes; then
		ok "candidate identity: manifest project.commit must match workflow checkout sha"
	else
		bad "candidate identity: checkout/sha mismatch reached imageidentity/writes"
	fi
fi
cand_reset
if ( FAKE_RECORD_VERIFY_OUT='{"record_valid":true,"assets_verified":false}' cand_run_step "$CAND_STEP_RECORD" && cand_run_step "$CAND_STEP_PRERELEASE" ) >/dev/null 2>&1; then
	bad "candidate record: assets_verified=false accepted"
else
	if [ ! -s "$CAND/state/gh-release-create.log" ]; then
		ok "candidate record: failed verification prevents Pre-release"
	else
		bad "candidate record: Pre-release attempted after failed record verification"
	fi
fi
cand_reset
if ( FAKE_RECORD_VERIFY_OUT='{"record_valid":false,"assets_verified":true}' cand_run_step "$CAND_STEP_RECORD" && cand_run_step "$CAND_STEP_PRERELEASE" ) >/dev/null 2>&1; then
	bad "candidate record: record_valid=false accepted"
else
	if [ ! -s "$CAND/state/gh-release-create.log" ]; then
		ok "candidate record: record_valid=false prevents Pre-release"
	else
		bad "candidate record: Pre-release attempted after invalid record"
	fi
fi
cand_reset
if ( GITHUB_RUN_ID=9999 && cand_run_chain "$CAND_STEP_IDENTITY" "$CAND_STEP_PUBLISH" "$CAND_STEP_PRERELEASE" ) >/dev/null 2>&1; then
	bad "candidate identity: run id mismatch accepted"
else
	if [ ! -s "$CAND/state/go.log" ] && [ ! -s "$CAND/state/gh-release-create.log" ] && cand_no_formal_writes; then
		ok "candidate identity: manifest run/build id must match current workflow run"
	else
		bad "candidate identity: run id mismatch reached imageidentity/writes"
	fi
fi
cand_reset
# Re-running failed jobs in attempt 3 reuses the successful artifact created in
# attempt 2 of the same run: an earlier attempt of the same run is accepted.
if ( GITHUB_RUN_ATTEMPT=3 && cand_run_chain "$CAND_STEP_IDENTITY" "$CAND_STEP_PUBLISH" "$CAND_STEP_PRERELEASE" ) >/dev/null 2>"$CAND/err"; then
	ok "candidate identity: earlier attempt artifact in the same run is reusable on rerun"
else
	bad "candidate identity: earlier attempt artifact rejected on rerun: $(cat "$CAND/err")"
fi
cand_reset
if ( GITHUB_RUN_ATTEMPT=1 && cand_run_chain "$CAND_STEP_IDENTITY" "$CAND_STEP_PUBLISH" "$CAND_STEP_PRERELEASE" ) >/dev/null 2>&1; then
	bad "candidate identity: artifact from a later attempt accepted"
else
	if [ ! -s "$CAND/state/go.log" ] && [ ! -s "$CAND/state/gh-release-create.log" ] && cand_no_formal_writes; then
		ok "candidate identity: artifact from a later attempt of the same run is rejected"
	else
		bad "candidate identity: later attempt artifact reached imageidentity/writes"
	fi
fi
cand_reset
if ( FAKE_GO_VERIFY_RC=1 && cand_run_chain "$CAND_STEP_IDENTITY" "$CAND_STEP_PUBLISH" "$CAND_STEP_RECORD" "$CAND_STEP_PRERELEASE" ) >/dev/null 2>&1; then
	bad "candidate identity: imageidentity verify-binary failure accepted"
else
	if [ ! -s "$CAND/state/image-identity.log" ] && [ ! -s "$CAND/state/candidaterecord.log" ] && [ ! -s "$CAND/state/gh-release-create.log" ] && cand_no_formal_writes; then
		ok "candidate identity: imageidentity verify-binary failure fails before publish/record/pre-release"
	else
		bad "candidate identity: verify-binary failure reached publish/record/pre-release"
	fi
fi
cand_reset
if ( FAKE_IDENTITY_ENV="$CAND/identity-badbase.env" && cand_run_chain "$CAND_STEP_IDENTITY" "$CAND_STEP_PUBLISH" "$CAND_STEP_PRERELEASE" ) >/dev/null 2>&1; then
	bad "candidate identity: manifest base image mismatch accepted"
else
	if [ ! -s "$CAND/state/image-identity.log" ] && [ ! -s "$CAND/state/gh-release-create.log" ] && cand_no_formal_writes; then
		ok "candidate identity: manifest base image mismatch fails closed"
	else
		bad "candidate identity: base image mismatch reached publish/pre-release"
	fi
fi
cand_reset
if ( FAKE_IDENTITY_ENV="$CAND/identity-badversion.env" && cand_run_chain "$CAND_STEP_IDENTITY" "$CAND_STEP_PUBLISH" "$CAND_STEP_PRERELEASE" ) >/dev/null 2>&1; then
	bad "candidate identity: manifest project version mismatch accepted"
else
	if [ ! -s "$CAND/state/image-identity.log" ] && [ ! -s "$CAND/state/gh-release-create.log" ] && cand_no_formal_writes; then
		ok "candidate identity: manifest project version mismatch fails closed"
	else
		bad "candidate identity: project version mismatch reached publish/pre-release"
	fi
fi
# Candidate tag/Pre-release conflict protection.
CAND_TAG_LINE="$(printf '%s\trefs/tags/v0.1.0-rc.1' "$MANIFEST_COMMIT")"
cand_reset
if cand_run_step "$CAND_STEP_TAGCHECK" >/dev/null 2>&1; then
	ok "candidate conflict: absent Git tag and Pre-release accepted"
else
	bad "candidate conflict: absent Git tag and Pre-release rejected"
fi
cand_reset
if ( FAKE_LS_REMOTE="$CAND_TAG_LINE" cand_run_step "$CAND_STEP_TAGCHECK" ) >/dev/null 2>&1; then
	bad "candidate conflict: existing Git tag accepted"
else
	if [ ! -s "$CAND/state/gh.log" ]; then
		ok "candidate conflict: existing Git tag rejected before GitHub API/Pre-release"
	else
		bad "candidate conflict: existing Git tag queried further state"
	fi
fi
cand_reset
if ( FAKE_GIT_LS_RC=2 cand_run_step "$CAND_STEP_TAGCHECK" ) >/dev/null 2>&1; then
	bad "candidate conflict: Git ls-remote failure accepted"
elif cand_no_release_writes; then
	ok "candidate conflict: Git ls-remote failure fails closed"
else
	bad "candidate conflict: Git ls-remote failure reached release writes"
fi
cand_reset
if ( FAKE_RELEASE_TAGS="v0.1.0-rc.1" cand_run_step "$CAND_STEP_TAGCHECK" ) >/dev/null 2>&1; then
	bad "candidate conflict: existing Pre-release accepted"
elif cand_no_release_writes; then
	ok "candidate conflict: existing Pre-release rejected"
else
	bad "candidate conflict: existing Pre-release reached release writes"
fi
cand_reset
if ( FAKE_GH_API_RC=1 cand_run_step "$CAND_STEP_TAGCHECK" ) >/dev/null 2>&1; then
	bad "candidate conflict: GitHub API failure accepted"
elif cand_no_release_writes; then
	ok "candidate conflict: GitHub API failure fails closed"
else
	bad "candidate conflict: GitHub API failure reached release writes"
fi
# Candidate OCI tag existence check.
cand_reset
if cand_run_step "$CAND_STEP_OCICHECK" >/dev/null 2>&1; then
	ok "candidate conflict: absent candidate OCI tag accepted"
else
	bad "candidate conflict: absent candidate OCI tag rejected"
fi
cand_reset
if ( FAKE_INSPECT_RC=0 cand_run_step "$CAND_STEP_OCICHECK" ) >/dev/null 2>&1; then
	bad "candidate conflict: existing OCI candidate tag accepted"
else
	if ! grep -q 'push' "$CAND/state/docker.log" 2>/dev/null; then
		ok "candidate conflict: existing OCI candidate tag rejected without push"
	else
		bad "candidate conflict: existing OCI candidate tag triggered push"
	fi
fi
cand_reset
if ( FAKE_INSPECT_ERR="network timeout" cand_run_step "$CAND_STEP_OCICHECK" ) >/dev/null 2>&1; then
	bad "candidate conflict: uncertain OCI tag query accepted"
elif ! grep -q 'push' "$CAND/state/docker.log" 2>/dev/null && cand_no_formal_writes; then
	ok "candidate conflict: uncertain OCI tag query fails closed"
else
	bad "candidate conflict: uncertain OCI tag query reached push"
fi
# Candidate publish/bundle/record gates.
cand_reset
if cand_run_step "$CAND_STEP_PUBLISH" >/dev/null 2>"$CAND/err" &&
	grep -Fq 'image_digest=sha256:1111111111111111111111111111111111111111111111111111111111111111' "$CAND/github_output" &&
	grep -Fq -- '--tag ghcr.io/example/repo:v0.1.0-rc.1' "$CAND/state/image-identity.log"; then
	ok "candidate publish: exact image_digest output accepted"
else
	bad "candidate publish: valid image identity publish rejected: $(cat "$CAND/err")"
fi
cand_reset
if ( FAKE_PUBLISH_RC=1 && cand_run_step "$CAND_STEP_PUBLISH" && cand_run_step "$CAND_STEP_BUNDLE" && cand_run_step "$CAND_STEP_RECORD" && cand_run_step "$CAND_STEP_PRERELEASE" ) >/dev/null 2>&1; then
	bad "candidate publish: image-identity publish failure accepted"
else
	if [ ! -s "$CAND/state/candidaterecord.log" ] && [ ! -s "$CAND/state/gh-release-create.log" ] && cand_no_formal_writes; then
		ok "candidate publish: image-identity publish failure prevents bundle/record/Pre-release writes"
	else
		bad "candidate publish: publish failure still produced record/Pre-release writes"
	fi
fi
cand_reset
if ( FAKE_PUBLISH_DIGEST='not-a-digest' cand_run_step "$CAND_STEP_PUBLISH" ) >/dev/null 2>&1; then
	bad "candidate publish: malformed digest accepted"
elif [ ! -s "$CAND/state/candidaterecord.log" ] && [ ! -s "$CAND/state/gh-release-create.log" ] && cand_no_formal_writes; then
	ok "candidate publish: malformed digest fails closed"
else
	bad "candidate publish: malformed digest reached record/release writes"
fi
cand_reset
if cand_run_step "$CAND_STEP_BUNDLE" >/dev/null 2>"$CAND/err" &&
	grep -Fq 'image-identity verify-bundle' "$CAND/state/image-identity.log" &&
	[ -s "$CAND/work/SHA256SUMS" ]; then
	ok "candidate bundle: SHA256SUMS generated and verify-bundle executed"
else
	bad "candidate bundle: valid bundle verification rejected: $(cat "$CAND/err")"
fi
cand_reset
if ( FAKE_BUNDLE_RC=1 && cand_run_chain "$CAND_STEP_BUNDLE" "$CAND_STEP_RECORD" "$CAND_STEP_PRERELEASE" ) >/dev/null 2>&1; then
	bad "candidate bundle: verify-bundle failure accepted"
else
	if [ ! -s "$CAND/state/candidaterecord.log" ] && [ ! -s "$CAND/state/gh-release-create.log" ] && cand_no_formal_writes; then
		ok "candidate bundle: verify-bundle failure prevents record/Pre-release"
	else
		bad "candidate bundle: verify-bundle failure reached record/Pre-release"
	fi
fi
cand_reset
if ( FAKE_RECORD_CREATE_RC=1 && cand_run_chain "$CAND_STEP_RECORD" "$CAND_STEP_PRERELEASE" ) >/dev/null 2>&1; then
	bad "candidate record: create failure accepted"
else
	if ! grep -Fq 'candidaterecord verify' "$CAND/state/candidaterecord.log" 2>/dev/null && [ ! -s "$CAND/state/gh-release-create.log" ] && cand_no_formal_writes; then
		ok "candidate record: create failure stops before verify/Pre-release"
	else
		bad "candidate record: verify/Pre-release ran after create failure"
	fi
fi
cand_reset
if ( FAKE_RECORD_CREATE_RC=1 && cand_run_chain "$CAND_STEP_PUBLISH" "$CAND_STEP_BUNDLE" "$CAND_STEP_RECORD" "$CAND_STEP_PRERELEASE" ) >/dev/null 2>&1; then
	bad "candidate publish: OCI push success followed by record failure accepted"
else
	if grep -Fq -- '--tag ghcr.io/example/repo:v0.1.0-rc.1' "$CAND/state/image-identity.log" &&
		grep -Fq 'image-identity verify-bundle' "$CAND/state/image-identity.log" &&
		grep -Fq 'candidaterecord create' "$CAND/state/candidaterecord.log" &&
		! grep -Fq 'candidaterecord verify' "$CAND/state/candidaterecord.log" &&
		[ ! -s "$CAND/state/gh-release-create.log" ] &&
		! grep -Eq 'delete|prune|remove' "$CAND/state/image-identity.log" &&
		cand_no_formal_writes; then
		ok "candidate publish: OCI tag push success then record failure leaves failed run without Pre-release/latest or cleanup"
	else
		bad "candidate publish: partial success state after record failure incorrect"
	fi
fi
cand_reset
if cand_run_step "$CAND_STEP_RECORD" >/dev/null 2>"$CAND/err" &&
	grep -Fq 'candidaterecord create' "$CAND/state/candidaterecord.log" &&
	grep -Fq 'candidaterecord verify' "$CAND/state/candidaterecord.log"; then
	ok "candidate record: create then full verify succeeds"
else
	bad "candidate record: valid verified record rejected: $(cat "$CAND/err")"
fi
# Candidate Pre-release success and failure behavior.
cand_reset
if cand_run_step "$CAND_STEP_PRERELEASE" >/dev/null 2>"$CAND/err" &&
	grep -Fq 'release-create release create v0.1.0-rc.1 candidate-record-v2.json build-manifest.json cloudflared-linux-amd64 image-identity.json SHA256SUMS --prerelease --target '"$MANIFEST_COMMIT" "$CAND/state/gh-release-create.log"; then
	ok "candidate Pre-release: candidate tag, five assets, project commit and --prerelease used"
else
	bad "candidate Pre-release: contract incomplete: $(cat "$CAND/err")"
fi
cand_reset
if ( FAKE_LS_REMOTE="$CAND_TAG_LINE" cand_run_step "$CAND_STEP_PRERELEASE" ) >/dev/null 2>&1; then
	bad "candidate Pre-release: existing Git tag accepted"
elif cand_no_release_writes; then
	ok "candidate Pre-release: existing Git tag blocks creation"
else
	bad "candidate Pre-release: created release or touched formal channels despite existing Git tag"
fi
cand_reset
if ( FAKE_RELEASE_TAGS="v0.1.0-rc.1" cand_run_step "$CAND_STEP_PRERELEASE" ) >/dev/null 2>&1; then
	bad "candidate Pre-release: existing Pre-release accepted"
elif cand_no_release_writes; then
	ok "candidate Pre-release: existing Pre-release rejected without overwrite"
else
	bad "candidate Pre-release: attempted overwrite or formal write for existing Pre-release"
fi
cand_reset
if ( FAKE_GH_API_RC=1 cand_run_step "$CAND_STEP_PRERELEASE" ) >/dev/null 2>&1; then
	bad "candidate Pre-release: GitHub API failure accepted"
elif cand_no_release_writes; then
	ok "candidate Pre-release: GitHub API failure fails closed"
else
	bad "candidate Pre-release: GitHub API failure reached release writes"
fi
cand_reset
if ( FAKE_GH_CREATE_RC=1 cand_run_step "$CAND_STEP_PRERELEASE" ) >/dev/null 2>&1; then
	bad "candidate Pre-release: create failure accepted"
else
	if ! grep -Eq 'update-latest|retag-formal|release create v0\.1\.0([[:space:]]|$)' "$CAND/state/gh-release-create.log" 2>/dev/null && cand_no_formal_writes; then
		ok "candidate Pre-release: failed Pre-release reports failure without touching formal channels"
	else
		bad "candidate Pre-release: failed Pre-release touched formal channels"
	fi
fi
if [ "$fail" -ne 0 ]; then
	echo "CI candidate workflow behavior tests: FAILED" >&2
	exit 1
fi
echo "CI candidate workflow behavior tests: OK"
