#!/bin/sh
set -eu

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

TAG="${1:-$(awk -F': *' '/^upstream_tag:/{print $2}' upstream.lock)}"
export GOPROXY="${GOPROXY:-https://goproxy.cn,direct}"
export GOSUMDB="${GOSUMDB:-off}"

echo "== file size =="
go run ./scripts/filesize/main.go

if [ "${VERIFY_SKIP_ASSEMBLE:-0}" = "1" ]; then
	echo "== assemble $TAG (using preassembled .build/$TAG) =="
	if [ ! -d ".build/$TAG" ]; then
		echo "error: VERIFY_SKIP_ASSEMBLE=1 but .build/$TAG is missing" >&2
		exit 2
	fi
	if [ -n "${EXPECTED_UPSTREAM_COMMIT:-}" ]; then
		GOT="$(git -C ".build/$TAG" rev-parse HEAD 2>/dev/null || true)"
		if [ "$GOT" != "$EXPECTED_UPSTREAM_COMMIT" ]; then
			echo "error: preassembled commit $GOT does not match expected $EXPECTED_UPSTREAM_COMMIT" >&2
			exit 1
		fi
	fi
else
	echo "== assemble $TAG =="
	./scripts/assemble.sh "$TAG"
fi

echo "== patch boundary =="
./scripts/check-patch-boundary.sh "$TAG"

cd ".build/$TAG"

echo "== build =="
go build ./...

echo "== tests =="
go test -skip 'TestConcurrentRequestsToSameDst' \
	./cache/... ./proxy/... ./ingress/... ./orchestration/... ./config/... ./cmd/cloudflared/tunnel/...

echo "== race =="
go test -race ./cache/...

echo "== vet =="
go vet ./cache/...

echo "== binary =="
mkdir -p dist
CGO_ENABLED=0 go build -trimpath -o dist/cloudflared ./cmd/cloudflared
./dist/cloudflared version

echo "verify OK ($TAG)"
