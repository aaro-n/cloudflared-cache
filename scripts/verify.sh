#!/bin/sh
# Unified build and verification gate for both test and release image flows.
# Both workflows assemble the fixed upstream snapshot first, resolve Go from
# the assembled go.mod, then call this script with VERIFY_SKIP_ASSEMBLE=1.
set -eu

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

TAG="${1:-$(awk -F': *' '/^upstream_tag:/{print $2}' upstream.lock)}"
export GOPROXY="${GOPROXY:-https://goproxy.cn,direct}"
export GOSUMDB="${GOSUMDB:-off}"

echo "== file size =="
go run ./scripts/filesize/main.go

echo "== decision register =="
./scripts/check-decisions.sh

echo "== CI helper tests =="
sh ./scripts/test-ci-scripts.sh
sh ./scripts/test-ci-build-flow.sh

echo "== helper Go tests =="
go test -count=1 scripts/buildmanifest/main.go scripts/buildmanifest/strictjson.go scripts/buildmanifest/main_test.go
go test -count=1 scripts/imageidentity/main.go scripts/imageidentity/main_test.go
echo "== candidaterecord module =="
(
	cd scripts/candidaterecord
	go test -count=1 ./...
	go vet ./...
)

if [ "${VERIFY_SKIP_ASSEMBLE:-0}" = "1" ]; then
	echo "== assemble $TAG (using preassembled .build/$TAG) =="
	if [ ! -d ".build/$TAG" ]; then
		echo "error: VERIFY_SKIP_ASSEMBLE=1 but .build/$TAG is missing" >&2
		exit 2
	fi
	if [ -n "${EXPECTED_UPSTREAM_COMMIT:-}" ]; then
		GOT="$(git -C ".build/$TAG" rev-parse HEAD 2>/dev/null || true)"
		if [ "$(git -C ".build/$TAG" cat-file -t "$GOT" 2>/dev/null || true)" != "commit" ]; then
			echo "error: preassembled HEAD $GOT is not a commit object" >&2
			exit 1
		fi
		if [ "$GOT" != "$EXPECTED_UPSTREAM_COMMIT" ]; then
			echo "error: preassembled commit $GOT does not match expected $EXPECTED_UPSTREAM_COMMIT" >&2
			exit 1
		fi
	fi
else
	echo "== assemble $TAG =="
	./scripts/assemble.sh "$TAG"
fi

echo "== required Go version =="
RESOLVER_OUT="$(GITHUB_OUTPUT= GITHUB_ENV= ./scripts/resolve-go-version.sh "$TAG")"
REQUIRED_GO="$(printf '%s\n' "$RESOLVER_OUT" | awk -F= '$1 == "version" { print $2; exit }')"
if [ -z "$REQUIRED_GO" ]; then
	echo "error: failed to parse required Go version from assembled go.mod" >&2
	exit 1
fi
ACTUAL_GO="$(go env GOVERSION)"
if [ "$ACTUAL_GO" != "go$REQUIRED_GO" ]; then
	echo "error: active Go $ACTUAL_GO does not match required go$REQUIRED_GO from .build/$TAG/go.mod" >&2
	exit 1
fi

echo "== patch boundary =="
./scripts/check-patch-boundary.sh "$TAG"

cd ".build/$TAG"

echo "== build =="
go build ./...

echo "== tests =="
go test -count=1 -skip 'TestConcurrentRequestsToSameDst' \
	./cache/... ./proxy/... ./ingress/... ./orchestration/... ./config/... ./cmd/cloudflared/tunnel/...

echo "== race =="
go test -race -count=1 ./cache/...

echo "== vet =="
go vet ./cache/...

echo "== binary =="
mkdir -p dist
CGO_ENABLED=0 go build -trimpath -o dist/cloudflared ./cmd/cloudflared
./dist/cloudflared version

echo "verify OK ($TAG)"
