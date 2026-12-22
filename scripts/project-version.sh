#!/bin/sh
# Project version authority: root VERSION file (strict MAJOR.MINOR.PATCH).
# Never reads upstream.lock or the local Go version.
set -eu

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
VERSION_FILE="$ROOT/VERSION"
[ -f "$VERSION_FILE" ] || {
	echo "error: missing project VERSION file" >&2
	exit 1
}
CR="$(printf '\r')"
VERSION=""
exec 3< "$VERSION_FILE"
if IFS= read -r VERSION <&3; then
	VERSION="${VERSION%"$CR"}"
fi
EXTRA=""
if IFS= read -r EXTRA <&3 || [ -n "$EXTRA" ]; then
	exec 3<&-
	echo "error: invalid project version in VERSION: extra content" >&2
	exit 1
fi
exec 3<&-
if [ -z "$VERSION" ] || [ "${#VERSION}" -gt 64 ]; then
	echo "error: invalid project version in VERSION: '$VERSION'" >&2
	exit 1
fi
case "$VERSION" in
	*[!0-9.]* | .* | *. | *..*)
		echo "error: invalid project version in VERSION: '$VERSION' (want MAJOR.MINOR.PATCH)" >&2
		exit 1
		;;
esac
OLD_IFS="$IFS"
IFS=.
set -- $VERSION
IFS="$OLD_IFS"
[ "$#" -eq 3 ] || {
	echo "error: invalid project version in VERSION: '$VERSION' (want MAJOR.MINOR.PATCH)" >&2
	exit 1
}
for part in "$@"; do
	case "$part" in
		'' | 0?*) echo "error: invalid project version in VERSION: '$VERSION' (invalid numeric segment)" >&2; exit 1 ;;
	esac
done
printf '%s\n' "$VERSION"
