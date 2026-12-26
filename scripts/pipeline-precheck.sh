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
valid_release_tag() {
	printf '%s\n' "$1" | grep -Eq '^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$'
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
RELEASE_TAG="${RELEASE_TAG:-}"
RELEASE_DRAFT="${RELEASE_DRAFT:-}"
RELEASE_PRERELEASE="${RELEASE_PRERELEASE:-}"
PROJECT_VERSION="$(./scripts/project-version.sh)"
if ! valid_tag "$PROJECT_VERSION"; then
	fail "project version is invalid: $PROJECT_VERSION"
fi

MODE=""
RELEASE_SKIP_REASON=""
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
			test | promote | recover) ;;
			*) fail "unsupported pipeline mode: $MODE" ;;
		esac
		;;
	schedule)
		MODE="auto"
		;;
	release)
		MODE="release"
		case "$RELEASE_DRAFT" in
			true | false) ;;
			*) fail "release draft state is invalid: '$RELEASE_DRAFT'" ;;
		esac
		case "$RELEASE_PRERELEASE" in
			true | false) ;;
			*) fail "release prerelease state is invalid: '$RELEASE_PRERELEASE'" ;;
		esac
		if [ "$RELEASE_DRAFT" = "true" ]; then
			RELEASE_SKIP_REASON="draft_release"
		elif [ "$RELEASE_PRERELEASE" = "true" ]; then
			RELEASE_SKIP_REASON="prerelease_release"
		fi
		;;
	*)
		fail "unsupported pipeline event: ${EVENT_NAME:-<empty>}"
		;;
esac

CANDIDATE_VERSION=""
CANDIDATE_TAG=""
PROJECT_REF=""
PROJECT_COMMIT=""
if [ "$MODE" = "promote" ] || [ "$MODE" = "recover" ]; then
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
fi

if [ "$MODE" = "release" ] && [ -z "$RELEASE_SKIP_REASON" ]; then
	if ! valid_release_tag "$RELEASE_TAG"; then
		fail "release tag must be v<project.version>: '$RELEASE_TAG'"
	fi
	if [ "$RELEASE_TAG" != "v${PROJECT_VERSION}" ]; then
		fail "release tag $RELEASE_TAG does not match project version v${PROJECT_VERSION}"
	fi
	if [ -n "$REF" ] && [ "$REF" != "refs/tags/${RELEASE_TAG}" ]; then
		fail "release event ref must be refs/tags/${RELEASE_TAG}: '$REF'"
	fi
	if ! PROJECT_COMMIT="$(git rev-parse HEAD 2>/dev/null)"; then
		fail "cannot resolve release checkout commit"
	fi
	if [ "$(git cat-file -t "$PROJECT_COMMIT" 2>/dev/null || true)" != "commit" ]; then
		fail "release checkout is not a commit object: $PROJECT_COMMIT"
	fi
	if ! valid_sha "$PROJECT_COMMIT"; then
		fail "release checkout commit is invalid: $PROJECT_COMMIT"
	fi
	PROJECT_REF="refs/tags/${RELEASE_TAG}"
	case "${GITHUB_RUN_NUMBER:-}" in
		'' | 0* | *[!0-9]*) fail "GITHUB_RUN_NUMBER is required for automatic candidate version" ;;
	esac
	CANDIDATE_VERSION="${PROJECT_VERSION}-rc.${GITHUB_RUN_NUMBER}"
	if [ "${#CANDIDATE_VERSION}" -gt 127 ]; then
		fail "automatic candidate version is too long"
	fi
	CANDIDATE_TAG="v${CANDIDATE_VERSION}"
fi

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
BASELINE_STATUS="none"
BASELINE_PROJECT_VERSION=""
BASELINE_PROJECT_COMMIT=""
BASELINE_IMAGE_REF=""
LATEST_MANIFEST_DIGEST=""
LATEST_CONFIG_DIGEST=""
LATEST_IMAGE_MISSING="false"
FORMAL_IMAGE_EXISTS="false"

case "$MODE" in
	promote | recover)
		WAIT_FOR_BUILD="false"
		NEED_AI="false"
		;;
	verify)
		WAIT_FOR_BUILD="true"
		NEED_AI="false"
		;;
	test | auto | release)
		WAIT_FOR_BUILD="true"
		NEED_AI="true"
		;;
esac

if [ "$MODE" != "promote" ] && [ "$MODE" != "recover" ]; then
	RESOLVE_UPSTREAM="true"
else
	RESOLVE_UPSTREAM="false"
fi

inspect_image_metadata() {
	INSPECT_REF="$1"
	INSPECTOR="${CANDIDATECORD_BIN:-${RUNNER_TEMP:-/tmp}/candidaterecord}"
	[ -x "$INSPECTOR" ] || fail "candidate record helper binary is missing or not executable"
	[ -n "${GHCR_READ_TOKEN:-}" ] || fail "GHCR read token is missing"
	GHCR_USERNAME_VALUE="${GHCR_USERNAME:-${GITHUB_ACTOR:-}}"
	[ -n "$GHCR_USERNAME_VALUE" ] || fail "GHCR username is missing"
	ERR_FILE="${RUNNER_TEMP:-${TMPDIR:-/tmp}}/cfc-inspect-image-$$.err"
	if ! META="$("$INSPECTOR" inspect-upstream \
		-reference "$INSPECT_REF" \
		-platform linux/amd64 \
		-allow-incomplete \
		-username "$GHCR_USERNAME_VALUE" \
		-token-env GHCR_READ_TOKEN 2>"$ERR_FILE")"; then
		if grep -Fq 'registry reference not found' "$ERR_FILE" 2>/dev/null; then
			rm -f "$ERR_FILE"
			return 2
		fi
		cat "$ERR_FILE" >&2 2>/dev/null || true
		rm -f "$ERR_FILE"
		fail "failed to read image OCI metadata: $INSPECT_REF"
	fi
	rm -f "$ERR_FILE"
	if ! printf '%s' "$META" | jq -e --arg ref "$INSPECT_REF" '
		(type == "object") and
		((keys | sort) == ["complete", "config_digest", "manifest_digest", "platform", "project_revision", "project_version", "reference", "upstream_revision", "upstream_tag"]) and
		(.reference == $ref) and
		(.platform == "linux/amd64") and
		(.manifest_digest | type == "string" and test("^sha256:[0-9a-f]{64}$")) and
		(.config_digest | type == "string" and test("^sha256:[0-9a-f]{64}$")) and
		(.upstream_tag | type == "string" and ((. == "") or test("^(0|[1-9][0-9]*)[.](0|[1-9][0-9]*)[.](0|[1-9][0-9]*)$"))) and
		(.upstream_revision | type == "string" and ((. == "") or test("^[0-9a-f]{40}([0-9a-f]{24})?$"))) and
		(.project_version | type == "string" and ((. == "") or test("^(0|[1-9][0-9]*)[.](0|[1-9][0-9]*)[.](0|[1-9][0-9]*)$"))) and
		(.project_revision | type == "string" and ((. == "") or test("^[0-9a-f]{40}([0-9a-f]{24})?$"))) and
		(.complete | type == "boolean")
	' >/dev/null 2>&1; then
		fail "image OCI metadata is invalid: $INSPECT_REF"
	fi
	return 0
}

set_complete_baseline() {
	BASELINE_TAG="$(printf '%s' "$META" | jq -r '.upstream_tag')"
	BASELINE_SHA="$(printf '%s' "$META" | jq -r '.upstream_revision')"
	BASELINE_PROJECT_VERSION="$(printf '%s' "$META" | jq -r '.project_version')"
	BASELINE_PROJECT_COMMIT="$(printf '%s' "$META" | jq -r '.project_revision')"
	BASELINE_IMAGE_REF="$INSPECT_REF"
	BASELINE_STATUS="available"
}

read_latest_metadata() {
	IMAGE_REF="ghcr.io/${GITHUB_REPOSITORY_LOWER}:latest"
	LATEST_RC=0
	inspect_image_metadata "$IMAGE_REF" || LATEST_RC=$?
	if [ "$LATEST_RC" -ne 0 ]; then
		return "$LATEST_RC"
	fi
	if [ "$(printf '%s' "$META" | jq -r '.complete')" != "true" ] ||
		[ "$(printf '%s' "$META" | jq -r '.upstream_tag')" = "" ] ||
		[ "$(printf '%s' "$META" | jq -r '.upstream_revision')" = "" ] ||
		[ "$(printf '%s' "$META" | jq -r '.project_version')" = "" ] ||
		[ "$(printf '%s' "$META" | jq -r '.project_revision')" = "" ]; then
		fail "formal latest OCI metadata is incomplete"
	fi
	LATEST_MANIFEST_DIGEST="$(printf '%s' "$META" | jq -r '.manifest_digest')"
	LATEST_CONFIG_DIGEST="$(printf '%s' "$META" | jq -r '.config_digest')"
	set_complete_baseline
}

read_baseline_image() {
	BASELINE_REF="$1"
	BASELINE_STATUS="none"
	BASELINE_TAG=""
	BASELINE_SHA=""
	BASELINE_PROJECT_VERSION=""
	BASELINE_PROJECT_COMMIT=""
	BASELINE_IMAGE_REF=""
	BASELINE_RC=0
	inspect_image_metadata "$BASELINE_REF" || BASELINE_RC=$?
	if [ "$BASELINE_RC" -eq 2 ]; then
		return 0
	fi
	if [ "$BASELINE_RC" -ne 0 ]; then
		return "$BASELINE_RC"
	fi
	if [ "$(printf '%s' "$META" | jq -r '.complete')" = "true" ]; then
		set_complete_baseline
	else
		BASELINE_STATUS="incomplete"
		echo "warning: previous image metadata is incomplete; AI gate will evaluate the current version only: $BASELINE_REF" >&2
	fi
	return 0
}

check_formal_image() {
	FORMAL_IMAGE_REF="ghcr.io/${GITHUB_REPOSITORY_LOWER}:v${PROJECT_VERSION}"
	INSPECTOR="${CANDIDATECORD_BIN:-${RUNNER_TEMP:-/tmp}/candidaterecord}"
	[ -x "$INSPECTOR" ] || fail "candidate record helper binary is missing or not executable"
	[ -n "${GHCR_READ_TOKEN:-}" ] || fail "GHCR read token is missing"
	GHCR_USERNAME_VALUE="${GHCR_USERNAME:-${GITHUB_ACTOR:-}}"
	[ -n "$GHCR_USERNAME_VALUE" ] || fail "GHCR username is missing"
	ERR_FILE="${RUNNER_TEMP:-${TMPDIR:-/tmp}}/cfc-inspect-formal-$$.err"
	if "$INSPECTOR" inspect-upstream \
		-reference "$FORMAL_IMAGE_REF" \
		-platform linux/amd64 \
		-username "$GHCR_USERNAME_VALUE" \
		-token-env GHCR_READ_TOKEN >/dev/null 2>"$ERR_FILE"; then
		rm -f "$ERR_FILE"
		FORMAL_IMAGE_EXISTS="true"
		return 0
	fi
	if grep -Fq 'registry reference not found' "$ERR_FILE" 2>/dev/null; then
		rm -f "$ERR_FILE"
		FORMAL_IMAGE_EXISTS="false"
		return 0
	fi
	cat "$ERR_FILE" >&2 2>/dev/null || true
	rm -f "$ERR_FILE"
	fail "failed to inspect formal OCI tag: $FORMAL_IMAGE_REF"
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


GITHUB_REPOSITORY_VALUE="${GITHUB_REPOSITORY:-}"
load_repository() {
	if ! printf '%s\n' "$GITHUB_REPOSITORY_VALUE" | grep -Eq '^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$'; then
		fail "GITHUB_REPOSITORY must be owner/repo"
	fi
	GITHUB_REPOSITORY_LOWER="$(printf '%s' "$GITHUB_REPOSITORY_VALUE" | tr 'A-Z' 'a-z')"
}

case "$MODE" in
	release)
		if [ -n "$RELEASE_SKIP_REASON" ]; then
			WAIT_FOR_BUILD="false"
			NEED_AI="false"
			RESOLVE_UPSTREAM="false"
			SKIP_REASON="$RELEASE_SKIP_REASON"
		else
			load_repository
			# A Release published by the Promote job already has its formal OCI
			# tag; its release event must not start a fresh Candidate build.
			check_formal_image
			if [ "$FORMAL_IMAGE_EXISTS" = "true" ]; then
				WAIT_FOR_BUILD="false"
				NEED_AI="false"
				RESOLVE_UPSTREAM="false"
				SKIP_REASON="formal_image_exists"
			else
				detect_upstream
				read_baseline_image "ghcr.io/${GITHUB_REPOSITORY_LOWER}:latest"
			fi
		fi
		;;
	auto)
		load_repository
		if ! REL_OUT="$(./scripts/resolve-project-release.sh)"; then
			fail "project Release resolution failed"
		fi
		REL_STATUS="$(printf '%s\n' "$REL_OUT" | awk -F= '$1 == "status" { print $2; exit }')"
		case "$REL_STATUS" in
			no_project_release)
				WAIT_FOR_BUILD="false"
				NEED_AI="false"
				RESOLVE_UPSTREAM="false"
				SKIP_REASON="no_project_release"
				;;
			project_release_exists)
				REL_TAG="$(printf '%s\n' "$REL_OUT" | awk -F= '$1 == "tag" { print $2; exit }')"
				REL_COMMIT="$(printf '%s\n' "$REL_OUT" | awk -F= '$1 == "commit" { print $2; exit }')"
				if ! valid_release_tag "$REL_TAG"; then
					fail "latest formal Release tag is invalid: $REL_TAG"
				fi
				if ! valid_sha "$REL_COMMIT"; then
					fail "latest formal Release commit is invalid: $REL_COMMIT"
				fi
				PROJECT_VERSION="${REL_TAG#v}"
				PROJECT_REF="refs/tags/${REL_TAG}"
				PROJECT_COMMIT="$REL_COMMIT"
				LATEST_RC=0
				read_latest_metadata || LATEST_RC=$?
				if [ "$LATEST_RC" -eq 2 ]; then
					# Schedule only updates an existing latest image; skip when absent.
					LATEST_IMAGE_MISSING="true"
					WAIT_FOR_BUILD="false"
					NEED_AI="false"
					RESOLVE_UPSTREAM="false"
					SKIP_REASON="no_latest_image"
				elif [ "$LATEST_RC" -ne 0 ]; then
					fail "failed to read formal latest OCI metadata"
				else
					detect_upstream
					if [ "$BASELINE_TAG" = "$UPSTREAM_TAG" ] &&
						[ "$BASELINE_SHA" = "$UPSTREAM_COMMIT" ]; then
						WAIT_FOR_BUILD="false"
						NEED_AI="false"
						SKIP_REASON="skip_unchanged"
					fi
				fi
				;;
			*)
				fail "unexpected project Release resolution status"
				;;
		esac
		;;
	test)
		load_repository
		detect_upstream
		read_baseline_image "ghcr.io/${GITHUB_REPOSITORY_LOWER}:test"
		;;
	verify)
		detect_upstream
		;;
	*)
		;;
esac

# Test and verify runs build from the checkout commit: resolve it once here so
# downstream identity checks and run summaries carry an explicit project commit
# instead of the GITHUB_SHA fallback. PROJECT_REF stays unset in these modes so
# the verify checkout keeps pinning the event SHA rather than the moving branch
# tip. Promote/recover resolve nothing here on purpose: their identity is read
# from the candidate record in prepare/release.
if [ "$MODE" = "test" ] || [ "$MODE" = "verify" ]; then
	if ! PROJECT_COMMIT="$(git rev-parse HEAD 2>/dev/null)"; then
		fail "cannot resolve checkout commit"
	fi
	if ! valid_sha "$PROJECT_COMMIT"; then
		fail "checkout commit is invalid: $PROJECT_COMMIT"
	fi
fi

# For skip paths the upstream snapshot is intentionally not resolved.
if [ "$RESOLVE_UPSTREAM" = "false" ]; then
	UPSTREAM_TAG=""
	UPSTREAM_COMMIT=""
fi

case "$MODE" in
	test) PUBLISH_TARGET="test" ;;
	release) PUBLISH_TARGET="candidate" ;;
	auto) PUBLISH_TARGET="upstream" ;;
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
emit baseline_status "$BASELINE_STATUS"
emit baseline_project_version "$BASELINE_PROJECT_VERSION"
emit baseline_project_commit "$BASELINE_PROJECT_COMMIT"
emit baseline_image_ref "$BASELINE_IMAGE_REF"
emit candidate_version "$CANDIDATE_VERSION"
emit candidate_tag "$CANDIDATE_TAG"
emit project_version "$PROJECT_VERSION"
emit project_ref "$PROJECT_REF"
emit project_commit "$PROJECT_COMMIT"
emit build_time "$BUILD_TIME"
emit latest_manifest_digest "$LATEST_MANIFEST_DIGEST"
emit latest_config_digest "$LATEST_CONFIG_DIGEST"
emit latest_image_missing "$LATEST_IMAGE_MISSING"
emit formal_image_exists "$FORMAL_IMAGE_EXISTS"
