#!/bin/sh
# Verify a downloaded pipeline-build artifact against the verify job outputs
# and the current workflow run identity. Shared by test, latest and candidate
# publish jobs; read-only except for exporting verified identity env values.
set -eu

EXPECTED_REF="${EXPECTED_GITHUB_REF:-refs/heads/main}"
if [ "${GITHUB_REF:-}" != "$EXPECTED_REF" ]; then
	echo "error: pipeline publish is only allowed from $EXPECTED_REF (got '${GITHUB_REF:-}')" >&2
	exit 1
fi
DISPATCH_SHA="${EXPECTED_PROJECT_COMMIT:-${GITHUB_SHA:-}}"
case "$DISPATCH_SHA" in
	'' | *[!0-9a-f]*) echo "error: expected project commit must be a full lowercase hexadecimal commit" >&2; exit 1 ;;
esac
if [ "${#DISPATCH_SHA}" -ne 40 ] && [ "${#DISPATCH_SHA}" -ne 64 ]; then
	echo "error: expected project commit must be a full lowercase hexadecimal commit" >&2
	exit 1
fi
if ! CHECKOUT_COMMIT="$(git rev-parse HEAD)"; then
	echo "error: cannot resolve workflow checkout commit" >&2
	exit 1
fi
	if [ "$CHECKOUT_COMMIT" != "$DISPATCH_SHA" ]; then
		echo "error: workflow checkout commit does not match expected project commit" >&2
		exit 1
	fi
MANIFEST_SHA="$(sha256sum build-manifest.json | awk '{print $1}')"
if [ "$MANIFEST_SHA" != "${EXPECTED_MANIFEST_SHA256:-}" ]; then
	echo "downloaded manifest SHA-256 mismatch" >&2
	exit 1
fi
BINARY_SHA="$(sha256sum cloudflared-linux-amd64 | awk '{print $1}')"
if [ "$BINARY_SHA" != "${EXPECTED_BINARY_SHA256:-}" ]; then
	echo "downloaded binary SHA-256 mismatch" >&2
	exit 1
fi
normalize_project_repo() {
	lower="$(printf '%s' "$1" | tr 'A-Z' 'a-z')"
	printf '%s\n' "$lower" | grep -Eq '^[a-z0-9]+((__|[._]|-+)[a-z0-9]+)*/[a-z0-9]+((__|[._]|-+)[a-z0-9]+)*$' || return 1
	printf '%s\n' "$lower"
}
MANIFEST_PROJECT_COMMIT="$(jq -er '.project.commit' build-manifest.json)"
MANIFEST_PROJECT_REPOSITORY="$(jq -er '.project.repository' build-manifest.json)"
MANIFEST_RUN_ID="$(jq -er '.run_id' build-manifest.json)"
MANIFEST_BUILD_ID="$(jq -er '.build_id' build-manifest.json)"
GITHUB_REPOSITORY_NORM="$(normalize_project_repo "$GITHUB_REPOSITORY")" || {
	echo "error: workflow repository must be a full owner/repo" >&2
	exit 1
}
MANIFEST_PROJECT_REPOSITORY_NORM="$(normalize_project_repo "$MANIFEST_PROJECT_REPOSITORY")" || {
	echo "error: manifest project repository must be a full owner/repo" >&2
	exit 1
}
EXPECTED_IMAGE_NAME="ghcr.io/${GITHUB_REPOSITORY_NORM}"
if [ "$MANIFEST_PROJECT_REPOSITORY_NORM" != "$GITHUB_REPOSITORY_NORM" ]; then
	echo "error: manifest project repository does not match workflow repository" >&2
	exit 1
fi
if [ "$MANIFEST_PROJECT_COMMIT" != "$CHECKOUT_COMMIT" ]; then
	echo "manifest project commit does not match workflow checkout commit" >&2
	exit 1
fi
if [ "$MANIFEST_RUN_ID" != "$GITHUB_RUN_ID" ]; then
	echo "manifest run identity does not match current workflow run" >&2
	exit 1
fi
case "${GITHUB_RUN_ATTEMPT:-}" in
	'' | 0* | *[!0-9]*) echo "error: GITHUB_RUN_ATTEMPT must be a positive decimal integer" >&2; exit 1 ;;
esac
case "$MANIFEST_BUILD_ID" in
	"${GITHUB_RUN_ID}-"*) MANIFEST_ATTEMPT="${MANIFEST_BUILD_ID#"${GITHUB_RUN_ID}-"}" ;;
	*) echo "error: manifest build identity does not belong to the current workflow run" >&2; exit 1 ;;
esac
case "$MANIFEST_ATTEMPT" in
	'' | 0* | *[!0-9]*) echo "error: manifest build attempt is invalid" >&2; exit 1 ;;
esac
# GitHub re-runs of failed jobs reuse successful job artifacts from the same
# run. Accept artifacts from an earlier attempt of this run, but never from a
# later attempt or a different run.
if [ "$MANIFEST_ATTEMPT" -lt 1 ] || [ "$MANIFEST_ATTEMPT" -gt "$GITHUB_RUN_ATTEMPT" ]; then
	echo "manifest build attempt is not from an earlier or current attempt of this run" >&2
	exit 1
fi
go run ./scripts/imageidentity/main.go verify-binary \
	-manifest build-manifest.json \
	-manifest-sha256 "$MANIFEST_SHA" \
	-binary cloudflared-linux-amd64 \
	-expected-name "cloudflared-linux-amd64"
ENV_FILE="$RUNNER_TEMP/identity.env"
go run ./scripts/imageidentity/main.go build-env \
	-manifest build-manifest.json \
	-manifest-sha256 "$MANIFEST_SHA" \
	-source "$PROJECT_SOURCE" > "$ENV_FILE"
BASE_FROM_MANIFEST="$(sed -n 's/^CLOUDFLARED_IMAGE=//p' "$ENV_FILE")"
if [ "$BASE_FROM_MANIFEST" != "${EXPECTED_BASE_IMAGE:-}" ]; then
	echo "manifest base image does not match verify job output" >&2
	exit 1
fi
PROJECT_VERSION="$(./scripts/project-version.sh)"
PROJECT_FROM_MANIFEST="$(sed -n 's/^PROJECT_VERSION=//p' "$ENV_FILE")"
if [ "$PROJECT_FROM_MANIFEST" != "$PROJECT_VERSION" ]; then
	echo "manifest project version does not match VERSION" >&2
	exit 1
fi
cat "$ENV_FILE" >> "$GITHUB_ENV"
echo "IMAGE_NAME=${EXPECTED_IMAGE_NAME}" >> "$GITHUB_ENV"
