#!/bin/sh
# Refuse to push when origin/main advanced during build.
set -eu
git fetch --depth=1 origin main
TIP="$(git rev-parse FETCH_HEAD)"
echo "built commit=$PROJECT_SHA"
echo "origin/main tip=$TIP"
if [ "$TIP" = "$PROJECT_SHA" ]; then
	echo "ok=true" >> "$GITHUB_OUTPUT"
	echo "project branch tip unchanged; push allowed"
else
	echo "ok=false" >> "$GITHUB_OUTPUT"
	echo "skip push: main advanced (built $PROJECT_SHA, tip $TIP)"
fi
