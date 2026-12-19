#!/bin/sh
# Resolve the exact Go toolchain required by the selected upstream snapshot.
# The assembled go.mod is authoritative; the local host Go version is never
# used as a fallback. Prints "version=<x.y.z>" and, when running in GitHub
# Actions, also writes the step output and EXPECTED_GO_VERSION build env.
set -eu

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
TAG="${1:-${UPSTREAM_TAG:-}}"
[ -n "$TAG" ] || {
	echo "error: missing upstream tag for Go version resolution" >&2
	exit 2
}
case "$TAG" in
	'' | [!A-Za-z0-9]* | *[!A-Za-z0-9._+-]* | *..*)
		echo "error: invalid upstream tag: $TAG" >&2
		exit 2
		;;
esac
if [ "${#TAG}" -gt 64 ]; then
	echo "error: invalid upstream tag: $TAG" >&2
	exit 2
fi

GOMOD="$ROOT/.build/$TAG/go.mod"
if [ ! -f "$GOMOD" ]; then
	echo "error: assembled go.mod not found: .build/$TAG/go.mod" >&2
	exit 1
fi
VERSION="$(awk '$1 == "go" { print $2; exit }' "$GOMOD")"
if ! printf '%s\n' "$VERSION" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+$'; then
	echo "error: unsupported go directive in .build/$TAG/go.mod: expected x.y.z, got '$VERSION'" >&2
	exit 1
fi

echo "required Go version from .build/$TAG/go.mod: go$VERSION" >&2
printf 'version=%s\n' "$VERSION"
if [ -n "${GITHUB_OUTPUT:-}" ]; then
	printf 'version=%s\n' "$VERSION" >> "$GITHUB_OUTPUT"
fi
if [ -n "${GITHUB_ENV:-}" ]; then
	printf 'EXPECTED_GO_VERSION=go%s\n' "$VERSION" >> "$GITHUB_ENV"
fi
