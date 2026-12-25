#!/bin/sh
# Unified pipeline precheck.
# Determines the pipeline mode from the GitHub event, validates main/ref/version
# inputs, resolves the latest published Cloudflare stable, and decides whether a
# build is needed. Read-only: no build, push, release or tag writes.
set -eu

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

emit() {
	if [ -n "${GITHUB_OUTPUT:-}" ]; then
		printf '%s=%s\n' "$1" "$2" >> "$GITHUB_OUTPUT"
	fi
	printf '%s=%s\n' "$1" "$2"
}
fail() {
	echo "error: $*" >&2
	exit 1
}
valid_tag() {
	printf '%s\n' "$1" | grep -Eq '^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$'
}
valid_sha() {
	printf '%s\n' "$1" | grep -Eq '^[0-9a-f]{40}([0-9a-f]{24})?$'
}
valid_build_time() {
	printf '%s\n' "$1" | grep -Eq '^[0-9]{8}T[0-9]{6}Z$'
}

EVENT_NAME="${EVENT_NAME:-}"
REF="${GITHUB_REF:-}"
INPUT_MODE="${INPUT_MODE:-}"
INPUT_CANDIDATE_VERSION="${INPUT_CANDIDATE_VERSION:-}"
PROJECT_VERSION="$(./scripts/project-version.sh)"
if ! valid_tag "$PROJECT_VERSION"; then
	fail "project version is invalid: $PROJECT_VERSION"
fi

case "$EVENT_NAME" in
	pull_request)
		MODE="verify"
		;;
	push)
		[ "$REF" = "refs/heads/main" ] || fail "push pipeline is only allowed from refs/heads/main"
		MODE="test"
		;;
	workflow_dispatch)
		[ "$REF" = "refs/heads/main" ] || fail "manual pipeline is only allowed from refs/heads/main"
		MODE="${INPUT_MODE:-test}"
		case "$MODE" in
			test | candidate | promote | recover) ;;
			*) fail "unsupported pipeline mode: $MODE" ;;
		esac
		;;
	schedule)
		MODE="auto"
		;;
	*)
		fail "unsupported pipeline event: ${EVENT_NAME:-<empty>}"
		;;
esac

CANDIDATE_VERSION=""
CANDIDATE_TAG=""
case "$MODE" in
	candidate | promote | recover)
		CANDIDATE_VERSION="$INPUT_CANDIDATE_VERSION"
		case "$CANDIDATE_VERSION" in
			"$PROJECT_VERSION"-rc.*)
				RC="${CANDIDATE_VERSION#"$PROJECT_VERSION"-rc.}"
				;;
			*)
				fail "candidate_version must be <project.version>-rc.<N> (project version $PROJECT_VERSION): '$CANDIDATE_VERSION'"
				;;
		esac
		case "$RC" in
			'' | 0* | *[!0-9]*)
				fail "candidate_version RC number must be a positive decimal integer without leading zeros: '$CANDIDATE_VERSION'"
				;;
		esac
		if [ "${#CANDIDATE_VERSION}" -gt 127 ]; then
			fail "candidate_version is too long (max 127 characters): '$CANDIDATE_VERSION'"
		fi
		CANDIDATE_TAG="v${CANDIDATE_VERSION}"
		;;
esac

if [ -n "${PIPELINE_BUILD_TIME:-}" ]; then
	BUILD_TIME="$PIPELINE_BUILD_TIME"
else
	BUILD_TIME="$(date -u +%Y%m%dT%H%M%SZ)"
fi
valid_build_time "$BUILD_TIME" || fail "build time is invalid: $BUILD_TIME"

WAIT_FOR_BUILD="false"
NEED_AI="false"
SKIP_REASON=""
UPSTREAM_TAG=""
UPSTREAM_COMMIT=""
BASELINE_TAG=""
BASELINE_SHA=""
LATEST_MANIFEST_DIGEST=""
LATEST_CONFIG_DIGEST=""
LATEST_IMAGE_MISSING="false"

case "$MODE" in
	promote | recover)
		WAIT_FOR_BUILD="false"
		NEED_AI="false"
		;;
	verify)
		WAIT_FOR_BUILD="true"
		NEED_AI="false"
		;;
	test | candidate | auto)
		WAIT_FOR_BUILD="true"
		NEED_AI="true"
		;;
esac

if [ "$MODE" != "promote" ] && [ "$MODE" != "recover" ]; then
	RESOLVE_UPSTREAM="true"
else
	RESOLVE_UPSTREAM="false"
fi

read_latest_metadata() {
	IMAGE_REF="ghcr.io/${GITHUB_REPOSITORY_LOWER}:latest"
	INSPECTOR="${CANDIDATECORD_BIN:-${RUNNER_TEMP:-/tmp}/candidaterecord}"
	[ -x "$INSPECTOR" ] || fail "candidate record helper binary is missing or not executable"
	[ -n "${GHCR_READ_TOKEN:-}" ] || fail "GHCR read token is missing"
	GHCR_USERNAME_VALUE="${GHCR_USERNAME:-${GITHUB_ACTOR:-}}"
	[ -n "$GHCR_USERNAME_VALUE" ] || fail "GHCR username is missing"
	ERR_FILE="${RUNNER_TEMP:-${TMPDIR:-/tmp}}/cfc-inspect-latest-$$.err"
	if ! META="$("$INSPECTOR" inspect-upstream \
		-reference "$IMAGE_REF" \
		-platform linux/amd64 \
		-username "$GHCR_USERNAME_VALUE" \
		-token-env GHCR_READ_TOKEN 2>"$ERR_FILE")"; then
		if grep -Fq 'registry reference not found' "$ERR_FILE" 2>/dev/null; then
			rm -f "$ERR_FILE"
			# Distinct return code: :latest image does not exist yet.
			return 2
		fi
		cat "$ERR_FILE" >&2 2>/dev/null || true
		rm -f "$ERR_FILE"
		fail "failed to read formal latest OCI metadata"
	fi
	rm -f "$ERR_FILE"
	if ! printf '%s' "$META" | jq -e --arg ref "$IMAGE_REF" '
		(type == "object") and
		((keys | sort) == ["config_digest", "manifest_digest", "platform", "reference", "upstream_revision", "upstream_tag"]) and
		(.reference == $ref) and
		(.platform == "linux/amd64") and
		(.manifest_digest | type == "string" and test("^sha256:[0-9a-f]{64}$")) and
		(.config_digest | type == "string" and test("^sha256:[0-9a-f]{64}$")) and
		(.upstream_tag | type == "string" and test("^(0|[1-9][0-9]*)[.](0|[1-9][0-9]*)[.](0|[1-9][0-9]*)$")) and
		(.upstream_revision | type == "string" and test("^[0-9a-f]{40}([0-9a-f]{24})?$"))
	' >/dev/null 2>&1; then
		fail "formal latest OCI metadata is invalid"
	fi
	LATEST_MANIFEST_DIGEST="$(printf '%s' "$META" | jq -r '.manifest_digest')"
	LATEST_CONFIG_DIGEST="$(printf '%s' "$META" | jq -r '.config_digest')"
	BASELINE_TAG="$(printf '%s' "$META" | jq -r '.upstream_tag')"
	BASELINE_SHA="$(printf '%s' "$META" | jq -r '.upstream_revision')"
}

detect_upstream() {
	if ! DETECT_OUT="$(./scripts/detect-upstream.sh)"; then
		fail "failed to resolve latest published stable upstream"
	fi
	UPSTREAM_TAG="$(printf '%s\n' "$DETECT_OUT" | awk -F= '$1 == "tag" { print $2; exit }')"
	UPSTREAM_COMMIT="$(printf '%s\n' "$DETECT_OUT" | awk -F= '$1 == "commit" { print $2; exit }')"
	if ! valid_tag "$UPSTREAM_TAG" || ! valid_sha "$UPSTREAM_COMMIT"; then
		fail "invalid upstream detection output"
	fi
}

read_latest_metadata_optional() {
	IMAGE_REF="ghcr.io/${GITHUB_REPOSITORY_LOWER}:latest"
	INSPECTOR="${CANDIDATECORD_BIN:-${RUNNER_TEMP:-/tmp}/candidaterecord}"
	[ -x "$INSPECTOR" ] || return 0
	[ -n "${GHCR_READ_TOKEN:-}" ] || return 0
	GHCR_USERNAME_VALUE="${GHCR_USERNAME:-${GITHUB_ACTOR:-}}"
	[ -n "$GHCR_USERNAME_VALUE" ] || return 0
	if ! META="$("$INSPECTOR" inspect-upstream \
		-reference "$IMAGE_REF" \
		-platform linux/amd64 \
		-username "$GHCR_USERNAME_VALUE" \
		-token-env GHCR_READ_TOKEN 2>/dev/null)"; then
		return 0
	fi
	if ! printf '%s' "$META" | jq -e --arg ref "$IMAGE_REF" '
		(type == "object") and
		((keys | sort) == ["config_digest", "manifest_digest", "platform", "reference", "upstream_revision", "upstream_tag"]) and
		(.reference == $ref) and
		(.platform == "linux/amd64") and
		(.manifest_digest | type == "string" and test("^sha256:[0-9a-f]{64}$")) and
		(.config_digest | type == "string" and test("^sha256:[0-9a-f]{64}$")) and
		(.upstream_tag | type == "string" and test("^(0|[1-9][0-9]*)[.](0|[1-9][0-9]*)[.](0|[1-9][0-9]*)$")) and
		(.upstream_revision | type == "string" and test("^[0-9a-f]{40}([0-9a-f]{24})?$"))
	' >/dev/null 2>&1; then
		return 0
	fi
	LATEST_MANIFEST_DIGEST="$(printf '%s' "$META" | jq -r '.manifest_digest')"
	LATEST_CONFIG_DIGEST="$(printf '%s' "$META" | jq -r '.config_digest')"
}

read_maintenance_baseline() {
	BASELINE_TAG="$(awk -F': *' '$1 == "upstream_tag" { print $2; exit }' upstream.lock 2>/dev/null || true)"
	BASELINE_SHA="$(awk -F': *' '$1 == "upstream_commit" { print $2; exit }' upstream.lock 2>/dev/null || true)"
	if ! valid_tag "$BASELINE_TAG" || ! valid_sha "$BASELINE_SHA"; then
		fail "maintenance baseline in upstream.lock is invalid"
	fi
}

case "$MODE" in
	auto | candidate)
		GITHUB_REPOSITORY_VALUE="${GITHUB_REPOSITORY:-}"
		if ! printf '%s\n' "$GITHUB_REPOSITORY_VALUE" | grep -Eq '^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$'; then
			fail "GITHUB_REPOSITORY must be owner/repo"
		fi
		GITHUB_REPOSITORY_LOWER="$(printf '%s' "$GITHUB_REPOSITORY_VALUE" | tr 'A-Z' 'a-z')"
		if ! RELEASE_OUT="$(./scripts/check-project-release.sh)"; then
			fail "project Release check failed"
		fi
		RELEASE_STATUS="$(printf '%s\n' "$RELEASE_OUT" | awk -F= '$1 == "status" { print $2; exit }')"
		case "$RELEASE_STATUS" in
			no_project_release)
				if [ "$MODE" = "auto" ]; then
					# Schedule never publishes or updates latest; it only skips
					# before GHCR/upstream when no formal project Release exists.
					WAIT_FOR_BUILD="false"
					NEED_AI="false"
					RESOLVE_UPSTREAM="false"
					SKIP_REASON="no_project_release"
				else
					# First-release bootstrap: a manual candidate is the only path
					# that can create the initial candidate/Pre-release before any
					# formal project Release or :latest image exists. Use the
					# maintenance baseline (upstream.lock) instead of latest OCI
					# metadata; schedule keeps refusing this bootstrap path.
					read_latest_metadata_optional
					if [ -z "$LATEST_MANIFEST_DIGEST" ]; then
						LATEST_IMAGE_MISSING="true"
					fi
					read_maintenance_baseline
					detect_upstream
				fi
				;;
			project_release_exists)
				LATEST_RC=0
				read_latest_metadata || LATEST_RC=$?
				if [ "$LATEST_RC" -eq 2 ]; then
					# A formal Release exists but its :latest image is not published
					# yet (first Release, or a release interrupted before latest).
					# Use the maintenance baseline and never let auto skip on this
					# state; other registry errors stay fail-closed.
					LATEST_IMAGE_MISSING="true"
					read_maintenance_baseline
					detect_upstream
				elif [ "$LATEST_RC" -ne 0 ]; then
					fail "failed to read formal latest OCI metadata"
				else
					detect_upstream
				fi
				if [ "$MODE" = "auto" ] &&
					[ "$LATEST_IMAGE_MISSING" = "false" ] &&
					[ "$BASELINE_TAG" = "$UPSTREAM_TAG" ] &&
					[ "$BASELINE_SHA" = "$UPSTREAM_COMMIT" ]; then
					WAIT_FOR_BUILD="false"
					NEED_AI="false"
					SKIP_REASON="skip_unchanged"
				fi
				;;
			*)
				fail "unexpected project Release status"
				;;
			esac
		;;
	test | verify)
		read_maintenance_baseline
		detect_upstream
		;;
	*)
		;;
esac

# Schedule changes enter the formal Candidate flow with an automatic RC
# version; they never publish latest directly. GITHUB_RUN_NUMBER is monotonic
# per repository and becomes the next candidate revision.
if [ "$MODE" = "auto" ] && [ "$SKIP_REASON" = "" ] && [ "$WAIT_FOR_BUILD" = "true" ]; then
	case "${GITHUB_RUN_NUMBER:-}" in
		'' | 0* | *[!0-9]*) fail "GITHUB_RUN_NUMBER is required for automatic candidate version" ;;
	esac
	CANDIDATE_VERSION="${PROJECT_VERSION}-rc.${GITHUB_RUN_NUMBER}"
	if [ "${#CANDIDATE_VERSION}" -gt 127 ]; then
		fail "automatic candidate version is too long"
	fi
	CANDIDATE_TAG="v${CANDIDATE_VERSION}"
fi

# For the auto no_project_release skip path the upstream snapshot is
# intentionally not resolved.
if [ "$MODE" = "auto" ] && [ "$RESOLVE_UPSTREAM" = "false" ]; then
	UPSTREAM_TAG=""
	UPSTREAM_COMMIT=""
fi

case "$MODE" in
	test) PUBLISH_TARGET="test" ;;
	auto | candidate) PUBLISH_TARGET="candidate" ;;
	promote | recover) PUBLISH_TARGET="$MODE" ;;
	verify) PUBLISH_TARGET="verify" ;;
esac

emit mode "$MODE"
emit publish_target "$PUBLISH_TARGET"
emit need_build "$WAIT_FOR_BUILD"
emit need_ai "$NEED_AI"
emit skip_reason "$SKIP_REASON"
emit upstream_tag "$UPSTREAM_TAG"
emit upstream_commit "$UPSTREAM_COMMIT"
emit baseline_tag "$BASELINE_TAG"
emit baseline_sha "$BASELINE_SHA"
emit candidate_version "$CANDIDATE_VERSION"
emit candidate_tag "$CANDIDATE_TAG"
emit project_version "$PROJECT_VERSION"
emit build_time "$BUILD_TIME"
emit latest_manifest_digest "$LATEST_MANIFEST_DIGEST"
emit latest_config_digest "$LATEST_CONFIG_DIGEST"
emit latest_image_missing "$LATEST_IMAGE_MISSING"
