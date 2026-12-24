#!/bin/sh
# Re-read the :latest tag immediately before an OCI push so a queued or older
# run cannot overwrite a newer latest published while this run was building.
# The precheck job records the latest manifest digest observed at the start of
# the run; this check requires the channel to still be in that state.
set -eu

[ -n "${IMAGE_NAME:-}" ] || { echo "error: IMAGE_NAME is required" >&2; exit 1; }
[ -n "${GITHUB_OUTPUT:-}" ] || { echo "error: GITHUB_OUTPUT is required" >&2; exit 1; }

TMP_DIR="$(mktemp -d "${TMPDIR:-/tmp}/cfc-latest-channel.XXXXXX")"
trap 'rm -rf "$TMP_DIR"' EXIT INT TERM
RAW_FILE="$TMP_DIR/latest.raw"
ERR_FILE="$TMP_DIR/latest.err"
CURRENT=""
QUERY_FAILED=false
if ! docker buildx imagetools inspect --raw "${IMAGE_NAME}:latest" >"$RAW_FILE" 2>"$ERR_FILE"; then
	QUERY_FAILED=true
elif [ -s "$RAW_FILE" ]; then
	DIGEST="$(sha256sum "$RAW_FILE" | awk '{print $1}')"
	CURRENT="sha256:${DIGEST}"
fi

EXPECTED="${EXPECTED_LATEST_MANIFEST_DIGEST:-}"
if [ -n "$EXPECTED" ]; then
	case "$EXPECTED" in
		sha256:*) ;;
		*)
			echo "error: expected latest manifest digest is invalid" >&2
			echo "ok=false" >> "$GITHUB_OUTPUT"
			exit 0
			;;
	esac
fi

OK=false
if [ "$QUERY_FAILED" = true ]; then
	if [ -n "$EXPECTED" ]; then
		echo "skip push: latest channel state could not be re-read (expected '${EXPECTED}')"
	elif grep -Eqi 'not found|manifest unknown|not exist|404' "$ERR_FILE"; then
		OK=true
		echo "latest channel is still absent; push allowed"
	else
		echo "skip push: latest channel state could not be re-read"
	fi
elif [ -n "$EXPECTED" ]; then
	if [ "$CURRENT" = "$EXPECTED" ]; then
		OK=true
		echo "latest channel unchanged; push allowed"
	else
		echo "skip push: latest channel changed while building (current '${CURRENT}' expected '${EXPECTED}')"
	fi
else
	if [ -z "$CURRENT" ]; then
		OK=true
		echo "latest channel absent; push allowed"
	else
		echo "skip push: latest channel was not expected to exist (current '${CURRENT}')"
	fi
fi

if [ "$OK" = true ]; then
	echo "ok=true" >> "$GITHUB_OUTPUT"
else
	echo "ok=false" >> "$GITHUB_OUTPUT"
fi
