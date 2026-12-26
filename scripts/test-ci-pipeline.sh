#!/bin/sh
# Offline tests for the unified pipeline precheck and workflow boundaries:
# - push main -> test only; pull_request -> verify only
# - test image never uses schedule or reads :test metadata
# - release published (formal, non-prerelease, tag v<version>) triggers Candidate flow
# - draft/prerelease release events are skipped; manual candidate dispatch is removed
# - schedule resolves latest formal Release tag/commit; skips when no Release,
#   no latest image, or upstream unchanged; otherwise publishes upstream tags
# - verify (assemble/tests/build) runs before AI gate; AI gate gates publish/candidate
# - candidate/promote/recover validation and formal approval boundary
set -eu

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"
TMP="$(mktemp -d "${TMPDIR:-/tmp}/cfc-pipeline.XXXXXX")"
cleanup() { rm -rf "$TMP"; }
trap cleanup EXIT INT TERM

fail=0
ok() { printf 'ok - %s\n' "$1"; }
bad() { printf 'not ok - %s\n' "$1" >&2; fail=1; }
field() { printf '%s\n' "$1" | awk -F= -v k="$2" '$1==k{print $2; exit}'; }
job_block() {
	awk -v job="$1" '
		/^jobs:/ { in_jobs=1; next }
		!in_jobs { next }
		$0 == "  " job ":" { p=1; next }
		p && /^  [^[:space:]]/ { exit }
		p { print }
	' "$2"
}

PIPE="$ROOT/.github/workflows/pipeline.yml"

# --- static pipeline structure and boundaries ---
events="$(awk '/^on:/{p=1;next} p && /^permissions:/{exit} p' "$PIPE" |
	awk '/^  [A-Za-z_][A-Za-z0-9_-]*:/{k=$0; sub(/^  /,"",k); sub(/:.*/,"",k); print k}' |
	sort | tr '\n' ',' | sed 's/,$//')"
if [ "$events" = "pull_request,push,release,schedule,workflow_dispatch" ] &&
	grep -A3 '^  push:' "$PIPE" | grep -Fq -- '- main' &&
	grep -A3 '^  release:' "$PIPE" | grep -Fq -- '- published' &&
	grep -q '^  schedule:' "$PIPE" &&
	grep -q '^  pull_request:' "$PIPE"; then
	ok "pipeline triggers: push main, pull_request, release published, workflow_dispatch and schedule"
else
	bad "pipeline triggers invalid: $events"
fi
publish_block="$(job_block publish "$PIPE")"
publish_upstream_block="$(job_block publish-upstream "$PIPE")"
candidate_block="$(job_block candidate "$PIPE")"
release_block="$(job_block release "$PIPE")"
prepare_block="$(job_block prepare "$PIPE")"
if printf '%s\n' "$publish_block" | grep -Fq "publish_target == 'test'" &&
	! printf '%s\n' "$publish_block" | grep -qi 'schedule' &&
	! printf '%s\n' "$publish_block" | grep -q ':latest' &&
	printf '%s\n' "$publish_block" | grep -Fq "github.event_name != 'pull_request'"; then
	ok "publish test: only push main/manual test, never PR or schedule, never latest"
else
	bad "publish test boundary invalid"
fi
if printf '%s\n' "$publish_upstream_block" | grep -Fq "publish_target == 'upstream'" &&
	printf '%s\n' "$publish_upstream_block" | grep -Fq "github.event_name == 'schedule'" &&
	printf '%s\n' "$publish_upstream_block" | grep -Fq 'needs: [precheck, verify, ai-gate]' &&
	printf '%s\n' "$publish_upstream_block" | grep -Fq -- '-t "${IMAGE_NAME}:latest"' &&
	printf '%s\n' "$publish_upstream_block" | grep -Fq 'v${UPSTREAM_TAG}-${PROJECT_VERSION}' &&
	printf '%s\n' "$publish_upstream_block" | grep -Fq 'check-latest-channel.sh' &&
	! printf '%s\n' "$publish_upstream_block" | grep -q '^    environment:' &&
	! printf '%s\n' "$publish_upstream_block" | grep -q 'contents: write'; then
	ok "publish-upstream: schedule only, after verify+AI, no Environment, no formal project writes"
else
	bad "publish-upstream boundary invalid"
fi
if ! grep -q '^  publish-latest:$' "$PIPE" &&
	! grep -Fq "publish_target == 'latest'" "$PIPE" &&
	! grep -Fq 'INPUT_MODE=latest' "$PIPE"; then
	ok "publish-latest: legacy direct latest job and manual latest mode removed"
else
	bad "publish-latest: legacy direct latest path still present"
fi
if printf '%s\n' "$candidate_block" | grep -Fq "publish_target == 'candidate'" &&
	printf '%s\n' "$candidate_block" | grep -Fq "github.event_name == 'release'" &&
	! printf '%s\n' "$candidate_block" | grep -q '^    environment:'; then
	ok "candidate: release-event triggered Candidate (no approval Environment at build)"
else
	bad "candidate boundary invalid"
fi
if printf '%s\n' "$release_block" | grep -q '^    environment: release-promotion$' &&
	printf '%s\n' "$release_block" | grep -Fq 'needs: [precheck, prepare]' &&
	printf '%s\n' "$prepare_block" | grep -Fq 'needs: precheck' &&
	printf '%s\n' "$prepare_block" | grep -Fq "needs.precheck.outputs.mode == 'promote' || needs.precheck.outputs.mode == 'recover'" &&
	! printf '%s\n' "$prepare_block" | grep -q '^    environment:' &&
	printf '%s\n' "$release_block" | grep -Fq "needs.precheck.outputs.mode == 'promote' || needs.precheck.outputs.mode == 'recover'"; then
	ok "formal release: prepare runs automatically, release waits for release-promotion approval"
else
	bad "formal release Environment/needs boundary invalid"
fi
if grep -A3 '^  verify:$' "$PIPE" | grep -Fq 'needs: precheck' &&
	grep -A3 '^  ai-gate:$' "$PIPE" | grep -Fq 'needs: [precheck, verify]' &&
	grep -A5 '^  ai-gate:$' "$PIPE" | grep -Fq "needs.precheck.outputs.need_build == 'true' && needs.precheck.outputs.need_ai == 'true'" &&
	grep -A4 '^  publish:$' "$PIPE" | grep -Fq 'needs: [precheck, verify, ai-gate]' &&
	grep -A4 '^  candidate:$' "$PIPE" | grep -Fq 'needs: [precheck, verify, ai-gate]'; then
	ok "verify runs before ai-gate; ai-gate gates publish/candidate"
else
	bad "ai-gate gating boundary invalid"
fi

# --- precheck behavior fixture ---
WORK="$TMP/work"
mkdir -p "$WORK/scripts" "$TMP/bin"
cp "$ROOT/scripts/pipeline-precheck.sh" "$WORK/scripts/pipeline-precheck.sh"
cp "$ROOT/scripts/project-version.sh" "$WORK/scripts/project-version.sh"
printf '0.1.0' > "$WORK/VERSION"
printf 'upstream_tag: 2026.12.2\nupstream_commit: 73fc76dfd2d2af8e9714d0b31fbb81b95e4f40df\n' > "$WORK/upstream.lock"
git init -q "$WORK"
git -C "$WORK" config user.email t@example.com
git -C "$WORK" config user.name t
git -C "$WORK" add VERSION upstream.lock scripts
git -C "$WORK" commit -qm c1
WORK_COMMIT="$(git -C "$WORK" rev-parse HEAD)"
STATE="$TMP/state"
mkdir -p "$STATE"
cat > "$WORK/scripts/detect-upstream.sh" <<'FAKE_DETECT'
#!/bin/sh
printf 'detect\n' >> "$FAKE_STATE/detect.log"
printf 'tag=%s\ncommit=%s\n' "${FAKE_UPSTREAM_TAG:-2026.12.3}" "${FAKE_UPSTREAM_COMMIT:-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa}"
FAKE_DETECT
cat > "$WORK/scripts/resolve-project-release.sh" <<'FAKE_RESOLVE'
#!/bin/sh
printf 'resolve\n' >> "$FAKE_STATE/release.log"
if [ "${FAKE_PROJECT_RELEASE:-project_release_exists}" = "no_project_release" ]; then
	printf 'status=no_project_release\n'
	exit 0
fi
printf 'status=project_release_exists\ntag=%s\ncommit=%s\n' \
	"${FAKE_PROJECT_TAG:-v0.1.0}" "${FAKE_PROJECT_COMMIT:-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa}"
FAKE_RESOLVE
cat > "$TMP/bin/candidaterecord" <<'FAKE_INSPECT'
#!/bin/sh
REF=""
PREV=""
for ARG in "$@"; do
	if [ "$PREV" = "-reference" ]; then
		REF="$ARG"
	fi
	PREV="$ARG"
done
printf 'inspect %s\n' "$REF" >> "$FAKE_STATE/inspect.log"
emit_meta() {
	ref="$1"; complete="$2"; utag="$3"; usha="$4"; pver="$5"; psha="$6"
	cat <<JSON
{"manifest_digest":"sha256:1111111111111111111111111111111111111111111111111111111111111111","config_digest":"sha256:2222222222222222222222222222222222222222222222222222222222222222","platform":"linux/amd64","reference":"${ref}","upstream_tag":"${utag}","upstream_revision":"${usha}","project_version":"${pver}","project_revision":"${psha}","complete":${complete}}
JSON
}
DEFAULT_UTAG="${FAKE_LATEST_TAG:-2026.12.2}"
DEFAULT_USHA="${FAKE_LATEST_SHA:-73fc76dfd2d2af8e9714d0b31fbb81b95e4f40df}"
DEFAULT_PSHA="bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
case "$REF" in
	*:latest)
		if [ "${FAKE_LATEST_MISSING:-0}" = "1" ]; then
			echo "registry reference not found: manifest unknown" >&2
			exit 1
		fi
		if [ "${FAKE_LATEST_AUTH_ERROR:-0}" = "1" ]; then
			echo "registry auth error (HTTP 401): unauthorized" >&2
			exit 1
		fi
		if [ "${FAKE_LATEST_INCOMPLETE:-0}" = "1" ]; then
			emit_meta "$REF" false "$DEFAULT_UTAG" "$DEFAULT_USHA" "" ""
			exit 0
		fi
		emit_meta "$REF" true "$DEFAULT_UTAG" "$DEFAULT_USHA" "0.1.0" "$DEFAULT_PSHA"
		;;
	*:test)
		if [ "${FAKE_TEST_MISSING:-0}" = "1" ]; then
			echo "registry reference not found: manifest unknown" >&2
			exit 1
		fi
		if [ "${FAKE_TEST_ERROR:-0}" = "1" ]; then
			echo "registry auth error (HTTP 401): unauthorized" >&2
			exit 1
		fi
		if [ "${FAKE_TEST_INCOMPLETE:-0}" = "1" ]; then
			emit_meta "$REF" false "$DEFAULT_UTAG" "$DEFAULT_USHA" "" ""
			exit 0
		fi
		emit_meta "$REF" true "$DEFAULT_UTAG" "$DEFAULT_USHA" "0.1.0" "$DEFAULT_PSHA"
		;;
	*)
		if [ "${FAKE_FORMAL_ERROR:-0}" = "1" ]; then
			echo "registry auth error (HTTP 401): unauthorized" >&2
			exit 1
		fi
		if [ "${FAKE_FORMAL_MISSING:-1}" = "1" ]; then
			echo "registry reference not found: manifest unknown" >&2
			exit 1
		fi
		emit_meta "$REF" true "$DEFAULT_UTAG" "$DEFAULT_USHA" "0.1.0" "$DEFAULT_PSHA"
		;;
esac
FAKE_INSPECT
chmod +x "$WORK/scripts/detect-upstream.sh" "$WORK/scripts/resolve-project-release.sh" "$TMP/bin/candidaterecord"

precheck_run() {
	label="$1"; shift
	rm -rf "$STATE"; mkdir -p "$STATE"
	: > "$TMP/out"; : > "$TMP/env"
	out="$(
		cd "$WORK" && env \
			PATH="$PATH" \
			FAKE_STATE="$STATE" \
			CANDIDATECORD_BIN="$TMP/bin/candidaterecord" \
			GHCR_READ_TOKEN="test-token" \
			GHCR_USERNAME="test-user" \
			GITHUB_RUN_NUMBER=7 \
			GITHUB_REPOSITORY="example/repo" \
			GITHUB_OUTPUT="$TMP/out" \
			GITHUB_ENV="$TMP/env" \
			sh ./scripts/pipeline-precheck.sh 2>"$TMP/err"
	)" || {
		bad "$label: precheck failed: $(cat "$TMP/err")"
		return 1
	}
	printf '%s\n' "$out"
}

out="$(EVENT_NAME=push GITHUB_REF=refs/heads/main precheck_run "push main" || true)"
if [ "$(field "$out" mode)" = "test" ] && [ "$(field "$out" publish_target)" = "test" ] &&
	[ "$(field "$out" need_build)" = "true" ] && [ "$(field "$out" need_ai)" = "true" ] &&
	[ "$(field "$out" baseline_status)" = "available" ] &&
	[ "$(field "$out" baseline_tag)" = "2026.12.2" ] &&
	[ "$(field "$out" baseline_sha)" = "73fc76dfd2d2af8e9714d0b31fbb81b95e4f40df" ] &&
	[ "$(field "$out" baseline_project_version)" = "0.1.0" ] &&
	[ "$(field "$out" baseline_project_commit)" = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb" ] &&
	[ "$(field "$out" project_commit)" = "$WORK_COMMIT" ] &&
	grep -Fq ':test' "$STATE/inspect.log" &&
	[ -s "$STATE/detect.log" ] && [ ! -s "$STATE/release.log" ]; then
	ok "precheck push main: builds test image with AI gate and old :test baseline, no latest target"
else
	bad "precheck push main output invalid: $out"
fi
out="$(EVENT_NAME=push GITHUB_REF=refs/heads/main FAKE_TEST_MISSING=1 precheck_run "push main first test image" || true)"
if [ "$(field "$out" mode)" = "test" ] && [ "$(field "$out" need_build)" = "true" ] &&
	[ "$(field "$out" baseline_status)" = "none" ] &&
	[ "$(field "$out" baseline_tag)" = "" ] && [ "$(field "$out" baseline_project_commit)" = "" ] &&
	[ -s "$STATE/detect.log" ]; then
	ok "precheck push main: first test image without :test continues with no baseline"
else
	bad "precheck push main missing :test path invalid: $out"
fi
out="$(EVENT_NAME=push GITHUB_REF=refs/heads/main FAKE_TEST_INCOMPLETE=1 precheck_run "push main incomplete test metadata" || true)"
if [ "$(field "$out" need_build)" = "true" ] &&
	[ "$(field "$out" baseline_status)" = "incomplete" ] &&
	[ "$(field "$out" baseline_tag)" = "" ] && [ "$(field "$out" baseline_project_commit)" = "" ]; then
	ok "precheck push main: incomplete old :test metadata degrades to current-only AI baseline"
else
	bad "precheck push main incomplete baseline path invalid: $out"
fi
out="$(set +e; EVENT_NAME=push GITHUB_REF=refs/heads/main FAKE_TEST_ERROR=1 precheck_run "push main test metadata error" >"$TMP/x" 2>"$TMP/xe"; echo $?; set -e)"
if [ "$out" != "0" ]; then
	ok "precheck rejects old :test metadata read failure"
else
	bad "precheck accepted old :test metadata read failure"
fi
out="$(EVENT_NAME=pull_request GITHUB_REF=refs/pull/7/merge precheck_run "pull request" || true)"
if [ "$(field "$out" mode)" = "verify" ] && [ "$(field "$out" publish_target)" = "verify" ] &&
	[ "$(field "$out" need_build)" = "true" ] && [ "$(field "$out" need_ai)" = "false" ] &&
	[ "$(field "$out" project_commit)" = "$WORK_COMMIT" ]; then
	ok "precheck pull_request: verify only, no publish/AI"
else
	bad "precheck pull_request output invalid: $out"
fi
out="$(EVENT_NAME=workflow_dispatch INPUT_MODE=test GITHUB_REF=refs/heads/main precheck_run "manual test" || true)"
if [ "$(field "$out" mode)" = "test" ] && [ "$(field "$out" publish_target)" = "test" ] &&
	[ "$(field "$out" project_commit)" = "$WORK_COMMIT" ]; then
	ok "precheck manual test: test image only"
else
	bad "precheck manual test output invalid: $out"
fi
out="$(set +e; EVENT_NAME=push GITHUB_REF=refs/heads/feature precheck_run "push nonmain" >"$TMP/x" 2>"$TMP/xe"; echo $?; set -e)"
if [ "$out" != "0" ]; then
	ok "precheck rejects push from non-main"
else
	bad "precheck accepted push from non-main"
fi

# release published: formal Release tag triggers Candidate flow
out="$(EVENT_NAME=release GITHUB_REF=refs/tags/v0.1.0 RELEASE_TAG=v0.1.0 RELEASE_DRAFT=false RELEASE_PRERELEASE=false \
	precheck_run "release formal" || true)"
if [ "$(field "$out" mode)" = "release" ] && [ "$(field "$out" publish_target)" = "candidate" ] &&
	[ "$(field "$out" need_build)" = "true" ] && [ "$(field "$out" need_ai)" = "true" ] &&
	[ "$(field "$out" candidate_version)" = "0.1.0-rc.7" ] &&
	[ "$(field "$out" candidate_tag)" = "v0.1.0-rc.7" ] &&
	[ "$(field "$out" project_ref)" = "refs/tags/v0.1.0" ] &&
	[ "$(field "$out" project_commit)" = "$WORK_COMMIT" ] &&
	[ "$(field "$out" baseline_status)" = "available" ] &&
	[ "$(field "$out" baseline_tag)" = "2026.12.2" ] &&
	[ "$(field "$out" baseline_sha)" = "73fc76dfd2d2af8e9714d0b31fbb81b95e4f40df" ] &&
	[ "$(field "$out" baseline_project_version)" = "0.1.0" ] &&
	[ "$(field "$out" baseline_project_commit)" = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb" ] &&
	[ "$(field "$out" upstream_tag)" = "2026.12.3" ] &&
	[ "$(field "$out" formal_image_exists)" = "false" ] &&
	[ ! -s "$STATE/release.log" ] &&
	grep -Fq ':v0.1.0' "$STATE/inspect.log" && grep -Fq ':latest' "$STATE/inspect.log"; then
	ok "precheck release published: validates tag/version, reads old :latest baseline and enters Candidate flow"
else
	bad "precheck release published path invalid: $out"
fi
out="$(EVENT_NAME=release GITHUB_REF=refs/tags/v0.1.0 RELEASE_TAG=v0.1.0 RELEASE_DRAFT=false RELEASE_PRERELEASE=false \
	FAKE_LATEST_MISSING=1 precheck_run "release first image" || true)"
if [ "$(field "$out" mode)" = "release" ] && [ "$(field "$out" need_build)" = "true" ] &&
	[ "$(field "$out" baseline_status)" = "none" ] &&
	[ "$(field "$out" baseline_tag)" = "" ] && [ "$(field "$out" baseline_project_commit)" = "" ] &&
	[ "$(field "$out" upstream_tag)" = "2026.12.3" ]; then
	ok "precheck release published: first formal image without :latest continues with no baseline"
else
	bad "precheck release published missing :latest path invalid: $out"
fi
out="$(EVENT_NAME=release GITHUB_REF=refs/tags/v0.1.0 RELEASE_TAG=v0.1.0 RELEASE_DRAFT=false RELEASE_PRERELEASE=false \
	FAKE_LATEST_INCOMPLETE=1 precheck_run "release incomplete latest" || true)"
if [ "$(field "$out" need_build)" = "true" ] &&
	[ "$(field "$out" baseline_status)" = "incomplete" ] &&
	[ "$(field "$out" baseline_tag)" = "" ]; then
	ok "precheck release published: incomplete old :latest metadata degrades to current-only AI baseline"
else
	bad "precheck release published incomplete baseline path invalid: $out"
fi
out="$(set +e; EVENT_NAME=release GITHUB_REF=refs/tags/v0.1.0 RELEASE_TAG=v0.1.0 RELEASE_DRAFT=false RELEASE_PRERELEASE=false \
	FAKE_LATEST_AUTH_ERROR=1 precheck_run "release latest metadata error" >"$TMP/x" 2>"$TMP/xe"; echo $?; set -e)"
if [ "$out" != "0" ]; then
	ok "precheck rejects old :latest baseline read failure on release"
else
	bad "precheck accepted old :latest baseline read failure on release"
fi
# Promote publishes the formal Release after its formal OCI tag already exists;
# that release event must not start a second Candidate build.
out="$(EVENT_NAME=release GITHUB_REF=refs/tags/v0.1.0 RELEASE_TAG=v0.1.0 RELEASE_DRAFT=false RELEASE_PRERELEASE=false \
	FAKE_FORMAL_MISSING=0 precheck_run "release already published" || true)"
if [ "$(field "$out" mode)" = "release" ] && [ "$(field "$out" skip_reason)" = "formal_image_exists" ] &&
	[ "$(field "$out" formal_image_exists)" = "true" ] &&
	[ "$(field "$out" need_build)" = "false" ] && [ "$(field "$out" need_ai)" = "false" ] &&
	[ ! -s "$STATE/detect.log" ]; then
	ok "precheck release: formal OCI tag already exists -> skip (promote-created Release)"
else
	bad "precheck release existing formal image path invalid: $out"
fi
err_rc="$(set +e; EVENT_NAME=release GITHUB_REF=refs/tags/v0.1.0 RELEASE_TAG=v0.1.0 RELEASE_DRAFT=false RELEASE_PRERELEASE=false \
	FAKE_FORMAL_ERROR=1 precheck_run "release formal inspect error" >"$TMP/x" 2>"$TMP/xe"; echo $?; set -e)"
if [ "$err_rc" != "0" ]; then
	ok "precheck rejects non-missing formal OCI tag read error"
else
	bad "precheck accepted non-missing formal OCI tag read error"
fi
out="$(EVENT_NAME=release GITHUB_REF=refs/tags/v0.1.0-rc.7 RELEASE_TAG=v0.1.0-rc.7 RELEASE_DRAFT=false RELEASE_PRERELEASE=true \
	precheck_run "release prerelease" || true)"
if [ "$(field "$out" skip_reason)" = "prerelease_release" ] && [ "$(field "$out" need_build)" = "false" ] &&
	[ "$(field "$out" need_ai)" = "false" ] && [ ! -s "$STATE/detect.log" ]; then
	ok "precheck release: prerelease event skipped without build"
else
	bad "precheck prerelease release path invalid: $out"
fi
out="$(EVENT_NAME=release GITHUB_REF=refs/tags/v0.1.0 RELEASE_TAG=v0.1.0 RELEASE_DRAFT=true RELEASE_PRERELEASE=false \
	precheck_run "release draft" || true)"
if [ "$(field "$out" skip_reason)" = "draft_release" ] && [ "$(field "$out" need_build)" = "false" ] &&
	[ ! -s "$STATE/detect.log" ]; then
	ok "precheck release: draft release skipped without build"
else
	bad "precheck draft release path invalid: $out"
fi
out="$(set +e; EVENT_NAME=release GITHUB_REF=refs/tags/v0.2.0 RELEASE_TAG=v0.2.0 RELEASE_DRAFT=false RELEASE_PRERELEASE=false \
	precheck_run "release tag mismatch" >"$TMP/x" 2>"$TMP/xe"; echo $?; set -e)"
if [ "$out" != "0" ]; then
	ok "precheck rejects release tag/version mismatch"
else
	bad "precheck accepted release tag/version mismatch"
fi

# schedule no formal Release: skip without GHCR/upstream
out="$(EVENT_NAME=schedule FAKE_PROJECT_RELEASE=no_project_release precheck_run "schedule no release" || true)"
if [ "$(field "$out" mode)" = "auto" ] && [ "$(field "$out" publish_target)" = "upstream" ] &&
	[ "$(field "$out" skip_reason)" = "no_project_release" ] &&
	[ "$(field "$out" need_build)" = "false" ] && [ "$(field "$out" need_ai)" = "false" ] &&
	[ "$(field "$out" upstream_tag)" = "" ] &&
	[ -s "$STATE/release.log" ] && [ ! -s "$STATE/detect.log" ] && [ ! -s "$STATE/inspect.log" ]; then
	ok "precheck schedule: no formal Release -> skip before GHCR and upstream"
else
	bad "precheck schedule no-release path invalid: $out detect=$(cat "$STATE/detect.log" 2>/dev/null)"
fi

# schedule formal Release + latest image missing: skip image build
out="$(EVENT_NAME=schedule FAKE_PROJECT_RELEASE=project_release_exists FAKE_LATEST_MISSING=1 \
	precheck_run "schedule latest missing" || true)"
if [ "$(field "$out" mode)" = "auto" ] && [ "$(field "$out" skip_reason)" = "no_latest_image" ] &&
	[ "$(field "$out" need_build)" = "false" ] && [ "$(field "$out" need_ai)" = "false" ] &&
	[ "$(field "$out" latest_image_missing)" = "true" ] &&
	[ "$(field "$out" project_ref)" = "refs/tags/v0.1.0" ] &&
	[ "$(field "$out" project_commit)" = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" ] &&
	[ ! -s "$STATE/detect.log" ]; then
	ok "precheck schedule: formal Release + missing latest image -> skip without upstream"
else
	bad "precheck schedule missing-latest path invalid: $out detect=$(cat "$STATE/detect.log" 2>/dev/null)"
fi
# registry errors other than missing image stay fail-closed
err_rc="$(set +e; EVENT_NAME=schedule FAKE_PROJECT_RELEASE=project_release_exists FAKE_LATEST_AUTH_ERROR=1 \
	precheck_run "schedule latest auth error" >"$TMP/x" 2>"$TMP/xe"; echo $?; set -e)"
if [ "$err_rc" != "0" ]; then
	ok "precheck rejects non-missing latest image metadata error"
else
	bad "precheck accepted non-missing latest image metadata error"
fi
err_rc="$(set +e; EVENT_NAME=schedule FAKE_PROJECT_RELEASE=project_release_exists FAKE_LATEST_INCOMPLETE=1 \
	precheck_run "schedule latest incomplete" >"$TMP/x" 2>"$TMP/xe"; echo $?; set -e)"
if [ "$err_rc" != "0" ]; then
	ok "precheck rejects incomplete latest image metadata on schedule"
else
	bad "precheck accepted incomplete latest image metadata on schedule"
fi

# schedule formal Release + unchanged: skip
out="$(EVENT_NAME=schedule FAKE_PROJECT_RELEASE=project_release_exists FAKE_UPSTREAM_TAG=2026.12.2 \
	FAKE_UPSTREAM_COMMIT=73fc76dfd2d2af8e9714d0b31fbb81b95e4f40df precheck_run "schedule unchanged" || true)"
if [ "$(field "$out" mode)" = "auto" ] && [ "$(field "$out" skip_reason)" = "skip_unchanged" ] &&
	[ "$(field "$out" need_build)" = "false" ] && [ "$(field "$out" need_ai)" = "false" ] &&
	[ "$(field "$out" baseline_status)" = "available" ] &&
	[ "$(field "$out" baseline_tag)" = "2026.12.2" ] &&
	[ "$(field "$out" baseline_project_version)" = "0.1.0" ] &&
	[ "$(field "$out" baseline_project_commit)" = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb" ] &&
	[ "$(field "$out" upstream_tag)" = "2026.12.2" ] &&
	[ "$(field "$out" project_ref)" = "refs/tags/v0.1.0" ]; then
	ok "precheck schedule: formal Release + unchanged upstream -> skip_unchanged"
else
	bad "precheck schedule unchanged path invalid: $out"
fi

# schedule formal Release + changed: upstream publish path
out="$(EVENT_NAME=schedule FAKE_PROJECT_RELEASE=project_release_exists FAKE_UPSTREAM_TAG=2026.12.3 \
	FAKE_UPSTREAM_COMMIT=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa precheck_run "schedule changed" || true)"
if [ "$(field "$out" mode)" = "auto" ] && [ "$(field "$out" publish_target)" = "upstream" ] &&
	[ "$(field "$out" skip_reason)" = "" ] &&
	[ "$(field "$out" need_build)" = "true" ] && [ "$(field "$out" need_ai)" = "true" ] &&
	[ "$(field "$out" baseline_status)" = "available" ] &&
	[ "$(field "$out" baseline_tag)" = "2026.12.2" ] &&
	[ "$(field "$out" baseline_project_version)" = "0.1.0" ] &&
	[ "$(field "$out" baseline_project_commit)" = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb" ] &&
	[ "$(field "$out" upstream_tag)" = "2026.12.3" ] &&
	[ "$(field "$out" upstream_commit)" = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" ] &&
	[ "$(field "$out" project_ref)" = "refs/tags/v0.1.0" ] &&
	[ "$(field "$out" project_commit)" = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" ] &&
	[ "$(field "$out" candidate_version)" = "" ]; then
	ok "precheck schedule: formal Release + changed upstream -> verify/AI upstream publish"
else
	bad "precheck schedule changed path invalid: $out"
fi

# manual latest/candidate modes removed
out="$(set +e; EVENT_NAME=workflow_dispatch INPUT_MODE=latest GITHUB_REF=refs/heads/main \
	precheck_run "manual latest" >"$TMP/x" 2>"$TMP/xe"; echo $?; set -e)"
if [ "$out" != "0" ]; then
	ok "precheck rejects removed manual latest mode"
else
	bad "precheck accepted removed manual latest mode"
fi
out="$(set +e; EVENT_NAME=workflow_dispatch INPUT_MODE=candidate INPUT_CANDIDATE_VERSION=0.1.0-rc.2 \
	GITHUB_REF=refs/heads/main precheck_run "manual candidate" >"$TMP/x" 2>"$TMP/xe"; echo $?; set -e)"
if [ "$out" != "0" ]; then
	ok "precheck rejects removed manual candidate mode"
else
	bad "precheck accepted removed manual candidate mode"
fi

# promote/recover: no build, no upstream resolution, no GHCR read
out="$(EVENT_NAME=workflow_dispatch INPUT_MODE=promote INPUT_CANDIDATE_VERSION=0.1.0-rc.1 \
	GITHUB_REF=refs/heads/main precheck_run "manual promote" || true)"
if [ "$(field "$out" mode)" = "promote" ] && [ "$(field "$out" publish_target)" = "promote" ] &&
	[ "$(field "$out" need_build)" = "false" ] && [ "$(field "$out" need_ai)" = "false" ] &&
	[ "$(field "$out" project_commit)" = "" ] &&
	[ ! -s "$STATE/detect.log" ] && [ ! -s "$STATE/inspect.log" ] && [ ! -s "$STATE/release.log" ]; then
	ok "precheck promote: reuses candidate, does not rebuild or read latest"
else
	bad "precheck promote path invalid: $out"
fi
out="$(EVENT_NAME=workflow_dispatch INPUT_MODE=recover INPUT_CANDIDATE_VERSION=0.1.0-rc.1 \
	GITHUB_REF=refs/heads/main precheck_run "manual recover" || true)"
if [ "$(field "$out" mode)" = "recover" ] && [ "$(field "$out" publish_target)" = "recover" ] &&
	[ "$(field "$out" need_build)" = "false" ] &&
	[ "$(field "$out" project_commit)" = "" ]; then
	ok "precheck recover: read-only preparation path without rebuild"
else
	bad "precheck recover path invalid: $out"
fi

# invalid inputs fail closed
out="$(set +e; EVENT_NAME=workflow_dispatch INPUT_MODE=nope GITHUB_REF=refs/heads/main \
	precheck_run "bad mode" >"$TMP/x" 2>"$TMP/xe"; echo $?; set -e)"
if [ "$out" != "0" ]; then
	ok "precheck rejects unsupported mode"
else
	bad "precheck accepted unsupported mode"
fi
out="$(set +e; EVENT_NAME=workflow_dispatch INPUT_MODE=promote INPUT_CANDIDATE_VERSION=0.1.0-rc.0 \
	GITHUB_REF=refs/heads/main precheck_run "bad rc" >"$TMP/x" 2>"$TMP/xe"; echo $?; set -e)"
if [ "$out" != "0" ]; then
	ok "precheck rejects candidate_version with leading-zero RC"
else
	bad "precheck accepted invalid candidate_version"
fi

if [ "$fail" -ne 0 ]; then
	echo "CI pipeline tests: FAILED" >&2
	exit 1
fi
echo "CI pipeline tests: OK"
