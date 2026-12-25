#!/bin/sh
# Offline tests for the unified pipeline precheck and workflow boundaries:
# - push main -> test only; pull_request -> verify only
# - test image never uses schedule or reads :test metadata
# - schedule auto skips before GHCR/upstream when no formal project Release
# - schedule auto enters Candidate flow only when formal Release exists and upstream changed
# - schedule never publishes or updates latest
# - AI gate runs between precheck and compile/test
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
		$0 ~ "^  " job ":$" { p=1; next }
		p && /^  [^[:space:]]/ { exit }
		p { print }
	' "$2"
}

PIPE="$ROOT/.github/workflows/pipeline.yml"

# --- static pipeline structure and boundaries ---
events="$(awk '/^on:/{p=1;next} p && /^permissions:/{exit} p' "$PIPE" |
	awk '/^  [A-Za-z_][A-Za-z0-9_-]*:/{k=$0; sub(/^  /,"",k); sub(/:.*/,"",k); print k}' |
	sort | tr '\n' ',' | sed 's/,$//')"
if [ "$events" = "pull_request,push,schedule,workflow_dispatch" ] &&
	grep -A3 '^  push:' "$PIPE" | grep -Fq -- '- main' &&
	grep -q '^  schedule:' "$PIPE" &&
	grep -q '^  pull_request:' "$PIPE"; then
	ok "pipeline triggers: push main, pull_request, workflow_dispatch and schedule"
else
	bad "pipeline triggers invalid: $events"
fi
publish_block="$(job_block publish "$PIPE")"
candidate_block="$(job_block candidate "$PIPE")"
release_block="$(job_block release "$PIPE")"
prepare_block="$(job_block prepare "$PIPE")"
if printf '%s\n' "$publish_block" | grep -Fq 'publish_target == '\''test'\''' &&
	! printf '%s\n' "$publish_block" | grep -qi 'schedule' &&
	! printf '%s\n' "$publish_block" | grep -q ':latest' &&
	printf '%s\n' "$publish_block" | grep -Fq 'github.event_name != '\''pull_request'\'''; then
	ok "publish test: only push main/manual test, never PR or schedule, never latest"
else
	bad "publish test boundary invalid"
fi
if ! grep -q '^  publish-latest:$' "$PIPE" &&
	! grep -Fq "publish_target == 'latest'" "$PIPE" &&
	! grep -Fq -- '-t "${IMAGE_NAME}:latest"' "$PIPE"; then
	ok "publish-latest: direct latest job removed; schedule/manual never publish latest directly"
else
	bad "publish-latest: direct latest publication path still present"
fi
if printf '%s\n' "$candidate_block" | grep -Fq "publish_target == 'candidate'" &&
	printf '%s\n' "$candidate_block" | grep -Fq "github.event_name == 'schedule'" &&
	printf '%s\n' "$candidate_block" | grep -Fq "github.event_name == 'workflow_dispatch'" &&
	printf '%s\n' "$candidate_block" | grep -Fq "github.ref == 'refs/heads/main'" &&
	! printf '%s\n' "$candidate_block" | grep -q '^    environment:'; then
	ok "candidate: schedule auto or manual main dispatch, no approval Environment"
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
if grep -A3 '^  ai-gate:$' "$PIPE" | grep -Fq 'needs: precheck' &&
	grep -A8 '^  verify:$' "$PIPE" | grep -Fq 'needs: [precheck, ai-gate]' &&
	grep -Fq "needs.precheck.outputs.need_build == 'true' && needs.precheck.outputs.need_ai == 'true'" "$PIPE" &&
	grep -Fq "needs.ai-gate.result == 'success'" "$PIPE"; then
	ok "ai-gate: runs after precheck and before verify/publish/candidate"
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
cp "$ROOT/scripts/upstream.lock" "$WORK/upstream.lock" 2>/dev/null || true
STATE="$TMP/state"
mkdir -p "$STATE"
cat > "$WORK/scripts/detect-upstream.sh" <<'FAKE_DETECT'
#!/bin/sh
printf 'detect\n' >> "$FAKE_STATE/detect.log"
printf 'tag=%s\ncommit=%s\n' "${FAKE_UPSTREAM_TAG:-2026.12.3}" "${FAKE_UPSTREAM_COMMIT:-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa}"
FAKE_DETECT
cat > "$WORK/scripts/check-project-release.sh" <<'FAKE_RELEASE'
#!/bin/sh
printf 'release\n' >> "$FAKE_STATE/release.log"
printf 'status=%s\n' "${FAKE_PROJECT_RELEASE:-project_release_exists}"
FAKE_RELEASE
cat > "$TMP/bin/candidaterecord" <<'FAKE_INSPECT'
#!/bin/sh
printf 'inspect %s\n' "$*" >> "$FAKE_STATE/inspect.log"
if [ "${FAKE_LATEST_MISSING:-0}" = "1" ]; then
	echo "registry reference not found: manifest unknown" >&2
	exit 1
fi
if [ "${FAKE_LATEST_AUTH_ERROR:-0}" = "1" ]; then
	echo "registry auth error (HTTP 401): unauthorized" >&2
	exit 1
fi
cat <<JSON
{"manifest_digest":"sha256:1111111111111111111111111111111111111111111111111111111111111111","config_digest":"sha256:2222222222222222222222222222222222222222222222222222222222222222","platform":"linux/amd64","reference":"${FAKE_LATEST_REF:-ghcr.io/example/repo:latest}","upstream_tag":"${FAKE_LATEST_TAG:-2026.12.2}","upstream_revision":"${FAKE_LATEST_SHA:-73fc76dfd2d2af8e9714d0b31fbb81b95e4f40df}"}
JSON
FAKE_INSPECT
chmod +x "$WORK/scripts/detect-upstream.sh" "$WORK/scripts/check-project-release.sh" "$TMP/bin/candidaterecord"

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
			GITHUB_RUN_NUMBER="${GITHUB_RUN_NUMBER:-7}" \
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
	[ -s "$STATE/detect.log" ]; then
	ok "precheck push main: builds test image with AI gate, no latest target"
else
	bad "precheck push main output invalid: $out"
fi
out="$(EVENT_NAME=pull_request GITHUB_REF=refs/pull/7/merge precheck_run "pull request" || true)"
if [ "$(field "$out" mode)" = "verify" ] && [ "$(field "$out" publish_target)" = "verify" ] &&
	[ "$(field "$out" need_build)" = "true" ] && [ "$(field "$out" need_ai)" = "false" ]; then
	ok "precheck pull_request: verify only, no publish/AI"
else
	bad "precheck pull_request output invalid: $out"
fi
out="$(EVENT_NAME=workflow_dispatch INPUT_MODE=test GITHUB_REF=refs/heads/main precheck_run "manual test" || true)"
if [ "$(field "$out" mode)" = "test" ] && [ "$(field "$out" publish_target)" = "test" ]; then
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

# schedule no formal Release: skip without GHCR/upstream
out="$(EVENT_NAME=schedule FAKE_PROJECT_RELEASE=no_project_release precheck_run "schedule no release" || true)"
if [ "$(field "$out" mode)" = "auto" ] && [ "$(field "$out" skip_reason)" = "no_project_release" ] &&
	[ "$(field "$out" need_build)" = "false" ] && [ "$(field "$out" need_ai)" = "false" ] &&
	[ "$(field "$out" upstream_tag)" = "" ] &&
	[ ! -s "$STATE/detect.log" ] && [ ! -s "$STATE/inspect.log" ]; then
	ok "precheck schedule: no formal Release -> skip before GHCR and upstream"
else
	bad "precheck schedule no-release path invalid: $out detect=$(cat "$STATE/detect.log" 2>/dev/null)"
fi

# schedule formal Release + latest image missing: never skip (first Release / image not published)
out="$(EVENT_NAME=schedule FAKE_PROJECT_RELEASE=project_release_exists FAKE_UPSTREAM_TAG=2026.12.2 \
	FAKE_UPSTREAM_COMMIT=73fc76dfd2d2af8e9714d0b31fbb81b95e4f40df FAKE_LATEST_MISSING=1 \
	precheck_run "schedule latest missing" || true)"
if [ "$(field "$out" mode)" = "auto" ] && [ "$(field "$out" publish_target)" = "candidate" ] &&
	[ "$(field "$out" skip_reason)" = "" ] &&
	[ "$(field "$out" need_build)" = "true" ] && [ "$(field "$out" need_ai)" = "true" ] &&
	[ "$(field "$out" latest_image_missing)" = "true" ] &&
	[ "$(field "$out" baseline_tag)" = "2026.12.2" ] &&
	[ "$(field "$out" candidate_version)" = "0.1.0-rc.7" ]; then
	ok "precheck schedule: formal Release + missing latest image -> candidate, never skip"
else
	bad "precheck schedule missing-latest path invalid: $out"
fi
# registry errors other than missing image stay fail-closed
err_rc="$(set +e; EVENT_NAME=schedule FAKE_PROJECT_RELEASE=project_release_exists FAKE_LATEST_AUTH_ERROR=1 \
	precheck_run "schedule latest auth error" >"$TMP/x" 2>"$TMP/xe"; echo $?; set -e)"
if [ "$err_rc" != "0" ]; then
	ok "precheck rejects non-missing latest image metadata error"
else
	bad "precheck accepted non-missing latest image metadata error"
fi

# schedule formal Release + unchanged: skip
out="$(EVENT_NAME=schedule FAKE_PROJECT_RELEASE=project_release_exists FAKE_UPSTREAM_TAG=2026.12.2 \
	FAKE_UPSTREAM_COMMIT=73fc76dfd2d2af8e9714d0b31fbb81b95e4f40df precheck_run "schedule unchanged" || true)"
if [ "$(field "$out" mode)" = "auto" ] && [ "$(field "$out" skip_reason)" = "skip_unchanged" ] &&
	[ "$(field "$out" need_build)" = "false" ] && [ "$(field "$out" need_ai)" = "false" ] &&
	[ "$(field "$out" baseline_tag)" = "2026.12.2" ] &&
	[ "$(field "$out" upstream_tag)" = "2026.12.2" ]; then
	ok "precheck schedule: formal Release + unchanged upstream -> skip_unchanged"
else
	bad "precheck schedule unchanged path invalid: $out"
fi

# schedule formal Release + changed: AI + verify + Candidate, never latest
out="$(EVENT_NAME=schedule FAKE_PROJECT_RELEASE=project_release_exists FAKE_UPSTREAM_TAG=2026.12.3 \
	FAKE_UPSTREAM_COMMIT=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa precheck_run "schedule changed" || true)"
if [ "$(field "$out" mode)" = "auto" ] && [ "$(field "$out" publish_target)" = "candidate" ] &&
	[ "$(field "$out" skip_reason)" = "" ] &&
	[ "$(field "$out" need_build)" = "true" ] && [ "$(field "$out" need_ai)" = "true" ] &&
	[ "$(field "$out" baseline_tag)" = "2026.12.2" ] &&
	[ "$(field "$out" upstream_tag)" = "2026.12.3" ] &&
	[ "$(field "$out" upstream_commit)" = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" ] &&
	[ "$(field "$out" candidate_version)" = "0.1.0-rc.7" ] &&
	[ "$(field "$out" candidate_tag)" = "v0.1.0-rc.7" ]; then
	ok "precheck schedule: formal Release + changed upstream -> AI/verify/Candidate"
else
	bad "precheck schedule changed path invalid: $out"
fi

# manual latest mode is removed; schedule never publishes latest directly
out="$(set +e; EVENT_NAME=workflow_dispatch INPUT_MODE=latest GITHUB_REF=refs/heads/main \
	precheck_run "manual latest" >"$TMP/x" 2>"$TMP/xe"; echo $?; set -e)"
if [ "$out" != "0" ]; then
	ok "precheck rejects removed manual latest mode"
else
	bad "precheck accepted removed manual latest mode"
fi

# manual candidate: validated tag, requires AI gate
out="$(EVENT_NAME=workflow_dispatch INPUT_MODE=candidate INPUT_CANDIDATE_VERSION=0.1.0-rc.2 \
	GITHUB_REF=refs/heads/main precheck_run "manual candidate" || true)"
if [ "$(field "$out" mode)" = "candidate" ] && [ "$(field "$out" publish_target)" = "candidate" ] &&
	[ "$(field "$out" candidate_tag)" = "v0.1.0-rc.2" ] && [ "$(field "$out" need_ai)" = "true" ]; then
	ok "precheck manual candidate: derives candidate tag and requires AI gate"
else
	bad "precheck manual candidate path invalid: $out"
fi
# first-release bootstrap: manual candidate without formal Release/latest image works
out="$(EVENT_NAME=workflow_dispatch INPUT_MODE=candidate INPUT_CANDIDATE_VERSION=0.1.0-rc.2 \
	GITHUB_REF=refs/heads/main FAKE_PROJECT_RELEASE=no_project_release FAKE_LATEST_MISSING=1 \
	precheck_run "candidate bootstrap" || true)"
if [ "$(field "$out" mode)" = "candidate" ] && [ "$(field "$out" publish_target)" = "candidate" ] &&
	[ "$(field "$out" candidate_tag)" = "v0.1.0-rc.2" ] && [ "$(field "$out" need_ai)" = "true" ] &&
	[ "$(field "$out" baseline_tag)" = "2026.12.2" ] &&
	[ "$(field "$out" upstream_tag)" = "2026.12.3" ]; then
	ok "precheck manual candidate: first-release bootstrap without formal Release/latest"
else
	bad "precheck manual candidate bootstrap path invalid: $out"
fi
# formal Release exists but its image/latest is missing: manual candidate still works
out3="$(EVENT_NAME=workflow_dispatch INPUT_MODE=candidate INPUT_CANDIDATE_VERSION=0.1.0-rc.3 \
	GITHUB_REF=refs/heads/main FAKE_PROJECT_RELEASE=project_release_exists FAKE_LATEST_MISSING=1 \
	precheck_run "candidate missing latest" || true)"
if [ "$(field "$out3" mode)" = "candidate" ] && [ "$(field "$out3" publish_target)" = "candidate" ] &&
	[ "$(field "$out3" candidate_tag)" = "v0.1.0-rc.3" ] && [ "$(field "$out3" need_ai)" = "true" ] &&
	[ "$(field "$out3" latest_image_missing)" = "true" ] &&
	[ "$(field "$out3" baseline_tag)" = "2026.12.2" ] &&
	[ "$(field "$out3" upstream_tag)" = "2026.12.3" ]; then
	ok "precheck manual candidate: formal Release with missing latest image uses maintenance baseline"
else
	bad "precheck manual candidate missing-latest path invalid: $out3"
fi
# schedule still skips (never bootstraps) without a formal Release
out2="$(EVENT_NAME=schedule FAKE_PROJECT_RELEASE=no_project_release FAKE_LATEST_MISSING=1 \
	precheck_run "schedule bootstrap guard" || true)"
if [ "$(field "$out2" skip_reason)" = "no_project_release" ] && [ "$(field "$out2" need_build)" = "false" ]; then
	ok "precheck schedule: never bootstraps without formal project Release"
else
	bad "precheck schedule bootstrap guard invalid: $out2"
fi

# promote/recover: no build, no upstream resolution, no GHCR read
out="$(EVENT_NAME=workflow_dispatch INPUT_MODE=promote INPUT_CANDIDATE_VERSION=0.1.0-rc.1 \
	GITHUB_REF=refs/heads/main precheck_run "manual promote" || true)"
if [ "$(field "$out" mode)" = "promote" ] && [ "$(field "$out" publish_target)" = "promote" ] &&
	[ "$(field "$out" need_build)" = "false" ] && [ "$(field "$out" need_ai)" = "false" ] &&
	[ ! -s "$STATE/detect.log" ] && [ ! -s "$STATE/inspect.log" ]; then
	ok "precheck promote: reuses candidate, does not rebuild or read latest"
else
	bad "precheck promote path invalid: $out"
fi
out="$(EVENT_NAME=workflow_dispatch INPUT_MODE=recover INPUT_CANDIDATE_VERSION=0.1.0-rc.1 \
	GITHUB_REF=refs/heads/main precheck_run "manual recover" || true)"
if [ "$(field "$out" mode)" = "recover" ] && [ "$(field "$out" publish_target)" = "recover" ] &&
	[ "$(field "$out" need_build)" = "false" ]; then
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
out="$(set +e; EVENT_NAME=workflow_dispatch INPUT_MODE=candidate INPUT_CANDIDATE_VERSION=0.1.0-rc.0 \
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
