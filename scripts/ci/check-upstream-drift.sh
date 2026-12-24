#!/bin/sh
# Refuse to push when the latest published stable upstream moved during build.
set -eu
OUT="$(GITHUB_OUTPUT= ./scripts/detect-upstream.sh)"
NOW_TAG="$(printf '%s\n' "$OUT" | awk -F= '/^tag=/{print $2}')"
NOW_COMMIT="$(printf '%s\n' "$OUT" | awk -F= '/^commit=/{print $2}')"
echo "built tag=$UPSTREAM_TAG commit=$UPSTREAM_SHA"
echo "detected tag=$NOW_TAG commit=$NOW_COMMIT"
if [ "$NOW_TAG" = "$UPSTREAM_TAG" ] && [ "$NOW_COMMIT" = "$UPSTREAM_SHA" ]; then
	echo "should_push=true" >> "$GITHUB_OUTPUT"
	echo "upstream unchanged; push allowed"
else
	echo "should_push=false" >> "$GITHUB_OUTPUT"
	echo "skip push: upstream moved during build (built $UPSTREAM_TAG/$UPSTREAM_SHA, latest $NOW_TAG/$NOW_COMMIT)"
fi
