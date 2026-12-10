#!/bin/sh
set -eu

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

LOCK_TAG="$(awk -F': *' '/^upstream_tag:/{print $2}' upstream.lock)"
TAG="${1:-$LOCK_TAG}"
DEST="$ROOT/.build/$TAG"

if [ ! -d "$DEST" ]; then
	echo "error: $DEST not assembled; run scripts/assemble.sh $TAG" >&2
	exit 2
fi

ALLOW="proxy/proxy.go
config/configuration.go
orchestration/config.go
orchestration/orchestrator.go
cmd/cloudflared/tunnel/configuration.go
cmd/cloudflared/tunnel/cmd.go"

# Diff against the assembled tag's own upstream commit (HEAD), not the moving
# upstream.lock baseline: auto-tracking a new tag must work, and upstream's own
# changes must not be mistaken for project patches. Tracked changes and
# untracked files are collected separately and checked together.
if ! changed="$(git -C "$DEST" diff --name-only HEAD -- .)"; then
	echo "error: git diff failed in $DEST" >&2
	exit 2
fi
if ! untracked="$(git -C "$DEST" ls-files --others --exclude-standard)"; then
	echo "error: git ls-files failed in $DEST" >&2
	exit 2
fi

fail=0
for f in $changed $untracked; do
	# cache/ is copied in, not patched; dist/ and the binary are build outputs.
	case "$f" in
	cache/* | dist/* | cloudflared) continue ;;
	esac
	ok=0
	for a in $ALLOW; do
		if [ "$f" = "$a" ]; then
			ok=1
		fi
	done
	if [ "$ok" -eq 0 ]; then
		echo "violation: $f" >&2
		fail=1
	fi
done

if [ "$fail" -ne 0 ]; then
	exit 1
fi
echo "patch boundary OK ($TAG)"
