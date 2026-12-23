#!/bin/sh
# Read-only scheduled upstream checker. It requires an existing formal project
# Release before reading GHCR :latest, compares the OCI upstream tag and
# revision with Cloudflare's latest published stable release, and stops at the
# AI compatibility gate placeholder. It never builds, publishes, creates a
# Candidate, invokes Promote, or writes formal tags/latest.
set -eu

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"
# shellcheck source=./ai-gate-lib.sh
. "$ROOT/scripts/ai-gate-lib.sh"

WATCH_TMP="$(mktemp -d "${TMPDIR:-/tmp}/cfc-upstream-watch.XXXXXX")"
cleanup() { rm -rf "$WATCH_TMP"; }
trap cleanup EXIT INT TERM

SUMMARY_FILE="${GITHUB_STEP_SUMMARY:-}"
write_summary() {
	if [ -n "$SUMMARY_FILE" ]; then
		printf '%s\n' "$1" >> "$SUMMARY_FILE"
	fi
}
emit_status() {
	if [ -n "${GITHUB_OUTPUT:-}" ]; then
		printf 'status=%s\n' "$1" >> "$GITHUB_OUTPUT"
	fi
	printf 'status=%s\n' "$1"
}
fail_watch() {
	reason="$1"
	echo "error: $reason" >&2
	write_summary "### upstream-check

- status: error
- reason: ${reason}

AI compatibility evaluation: NOT RUN — reserved only"
	emit_status error
	exit 1
}

EVENT_NAME="${EVENT_NAME:-}"
if [ "$EVENT_NAME" != "schedule" ] && [ "$EVENT_NAME" != "workflow_dispatch" ]; then
	fail_watch "unsupported event name: ${EVENT_NAME:-<empty>}"
fi
if [ "$EVENT_NAME" = "workflow_dispatch" ] && [ "${GITHUB_REF:-}" != "refs/heads/main" ]; then
	fail_watch "manual upstream check is only allowed from refs/heads/main"
fi
REPOSITORY="${GITHUB_REPOSITORY:-}"
if ! printf '%s\n' "$REPOSITORY" | grep -Eq '^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$'; then
	fail_watch "GITHUB_REPOSITORY must be owner/repo"
fi
REPOSITORY_LOWER="$(printf '%s' "$REPOSITORY" | tr 'A-Z' 'a-z')"
if ! command -v jq >/dev/null 2>&1; then
	fail_watch "jq is required"
fi
if ! command -v sha256sum >/dev/null 2>&1; then
	fail_watch "sha256sum is required"
fi

# 1. Formal project Release precondition. No GHCR access before this passes.
if ! RELEASE_OUT="$(./scripts/check-project-release.sh)"; then
	fail_watch "project Release check failed"
fi
RELEASE_STATUS="$(printf '%s\n' "$RELEASE_OUT" | awk -F= '$1 == "status" { print $2; exit }')"
case "$RELEASE_STATUS" in
	no_project_release)
		write_summary "### upstream-check

- status: no_project_release
- reason: no formally published project Release exists
- GHCR :latest was not accessed.

AI compatibility evaluation: NOT RUN — reserved only
AI gate: NOT RUN (no formal project Release)"
		emit_status no_project_release
		exit 0
		;;
	project_release_exists) ;;
	*)
		fail_watch "unexpected project Release status"
		;;
esac

# 2. Read the formal latest image metadata (manifest/index + config only).
INSPECTOR="${CANDIDATECORD_BIN:-${RUNNER_TEMP:-/tmp}/candidaterecord}"
if [ ! -x "$INSPECTOR" ]; then
	fail_watch "candidate record helper binary is missing or not executable"
fi
if [ -z "${GHCR_READ_TOKEN:-}" ]; then
	fail_watch "GHCR read token is missing"
fi
GHCR_USERNAME_VALUE="${GHCR_USERNAME:-${GITHUB_ACTOR:-}}"
if [ -z "$GHCR_USERNAME_VALUE" ]; then
	fail_watch "GHCR username is missing"
fi
IMAGE_REF="ghcr.io/${REPOSITORY_LOWER}:latest"
if ! META="$("$INSPECTOR" inspect-upstream \
	-reference "$IMAGE_REF" \
	-platform linux/amd64 \
	-username "$GHCR_USERNAME_VALUE" \
	-token-env GHCR_READ_TOKEN)"; then
	fail_watch "failed to read formal latest OCI metadata"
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
	fail_watch "formal latest OCI metadata is invalid"
fi
OLD_TAG="$(printf '%s' "$META" | jq -r '.upstream_tag')"
OLD_SHA="$(printf '%s' "$META" | jq -r '.upstream_revision')"
OLD_MANIFEST_DIGEST="$(printf '%s' "$META" | jq -r '.manifest_digest')"
OLD_CONFIG_DIGEST="$(printf '%s' "$META" | jq -r '.config_digest')"

# 3. Resolve Cloudflare's latest published stable tag + peeled commit.
if ! DETECT_OUT="$(./scripts/detect-upstream.sh)"; then
	fail_watch "failed to resolve latest published stable upstream"
fi
NEW_TAG="$(printf '%s\n' "$DETECT_OUT" | awk -F= '$1 == "tag" { print $2; exit }')"
NEW_SHA="$(printf '%s\n' "$DETECT_OUT" | awk -F= '$1 == "commit" { print $2; exit }')"
if ! printf '%s\n' "$NEW_TAG" | grep -Eq '^(0|[1-9][0-9]*)\.[0-9]+\.[0-9]+$' ||
	! printf '%s\n' "$NEW_SHA" | grep -Eq '^[0-9a-f]{40}([0-9a-f]{24})?$'; then
	fail_watch "invalid upstream detection output"
fi

# 4. Compare both tag and commit. Any difference is treated as changed.
if [ "$OLD_TAG" = "$NEW_TAG" ] && [ "$OLD_SHA" = "$NEW_SHA" ]; then
	write_summary "### upstream-check

- status: skip_unchanged
- latest upstream tag: ${OLD_TAG}
- latest upstream commit: ${OLD_SHA}
- detected upstream tag: ${NEW_TAG}
- detected upstream commit: ${NEW_SHA}
- latest manifest digest: ${OLD_MANIFEST_DIGEST}
- latest config digest: ${OLD_CONFIG_DIGEST}

AI compatibility evaluation: NOT RUN — reserved only
AI gate: NOT RUN (unchanged)"
	emit_status skip_unchanged
	exit 0
fi

# 5. Changed: fetch read-only upstream change summary and run the fixed AI gate.
# No auto Candidate/Promote.
CHANGE_SUMMARY_FILE="$WATCH_TMP/upstream-change-summary.json"
if ! ./scripts/upstream-change-summary.sh "$OLD_TAG" "$NEW_TAG" > "$CHANGE_SUMMARY_FILE"; then
	fail_watch "failed to fetch upstream change summary"
fi
run_ai_gate "$ROOT/scripts/ai-compatibility-gate.sh" \
	--latest-tag "$OLD_TAG" \
	--latest-sha "$OLD_SHA" \
	--upstream-tag "$NEW_TAG" \
	--upstream-sha "$NEW_SHA" \
	--change-summary-file "$CHANGE_SUMMARY_FILE"
EVALUATOR_DISPLAY="${AI_GATE_EVALUATOR:-not-configured}"
AI_EVALUATION_LINE="AI compatibility evaluation: completed"
if [ "$EVALUATOR_DISPLAY" = "not-configured" ]; then
	EVALUATOR_DISPLAY="not configured"
	AI_EVALUATION_LINE="AI compatibility evaluation: NOT RUN — reserved only"
fi
case "$AI_GATE_RESULT" in
	UNCERTAIN | FAIL | BLOCKER)
		write_summary "### upstream-check

- status: changed_blocked_ai
- latest upstream tag: ${OLD_TAG}
- latest upstream commit: ${OLD_SHA}
- detected upstream tag: ${NEW_TAG}
- detected upstream commit: ${NEW_SHA}
- latest manifest digest: ${OLD_MANIFEST_DIGEST}
- latest config digest: ${OLD_CONFIG_DIGEST}

${AI_EVALUATION_LINE}
AI gate: ${AI_GATE_RESULT} (${EVALUATOR_DISPLAY})
Automatic Candidate creation: NOT RUN — manual Candidate/Promote path only"
		emit_status changed_blocked_ai
		exit 0
		;;
	PASS)
		write_summary "### upstream-check

- status: changed_ai_pass
- latest upstream tag: ${OLD_TAG}
- latest upstream commit: ${OLD_SHA}
- detected upstream tag: ${NEW_TAG}
- detected upstream commit: ${NEW_SHA}
- latest manifest digest: ${OLD_MANIFEST_DIGEST}
- latest config digest: ${OLD_CONFIG_DIGEST}

${AI_EVALUATION_LINE}
AI gate: PASS (${EVALUATOR_DISPLAY})
Automatic Candidate creation: NOT RUN — manual Candidate/Promote path only"
		emit_status changed_ai_pass
		exit 0
		;;
	*)
		fail_watch "invalid AI gate result"
		;;
esac
