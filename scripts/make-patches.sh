#!/bin/sh
set -eu

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

TAG="${1:-${UPSTREAM_TAG:-}}"
[ -n "$TAG" ] || { echo "error: missing upstream tag" >&2; exit 2; }
DEST="$ROOT/.build/$TAG"

if [ ! -d "$DEST" ]; then
	echo "error: $DEST not assembled; run scripts/assemble.sh $TAG" >&2
	exit 2
fi

mkdir -p patches

gen() {
	name="$1"
	shift
	out="patches/$name.patch"
	# 0006 touches subcommands.go, whose first CLI flag after the insertion
	# point differs between 2026.12.0 (postQuantumFlag) and 2026.12.2
	# (newPostQuantumFlag). Two trailing context lines keep the hunk applicable
	# to both the maintenance baseline and current stable.
	diff_opts=""
	case "$name" in
	0006-tunnel-cmd) diff_opts="-U2" ;;
	esac
	if git -C "$DEST" diff --quiet HEAD -- "$@"; then
		if [ -e "$out" ]; then
			rm -f "$out"
			echo "removed $out"
		fi
	else
		git -C "$DEST" diff $diff_opts HEAD -- "$@" > "$out"
		echo "wrote $out"
	fi
}

gen 0001-proxy proxy/proxy.go
gen 0002-config config/configuration.go
gen 0003-orchestration-config orchestration/config.go
gen 0004-orchestrator orchestration/orchestrator.go
gen 0005-tunnel-config cmd/cloudflared/tunnel/configuration.go
gen 0006-tunnel-cmd cmd/cloudflared/tunnel/cmd.go cmd/cloudflared/tunnel/subcommands.go
