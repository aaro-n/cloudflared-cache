#!/bin/sh
set -eu

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

TAG="${1:-$(awk -F': *' '/^upstream_tag:/{print $2}' upstream.lock)}"
export GOPROXY="${GOPROXY:-https://goproxy.cn,direct}"
export GOSUMDB="${GOSUMDB:-off}"

echo "== file size =="
go run ./scripts/filesize/main.go

echo "== assemble $TAG =="
./scripts/assemble.sh "$TAG"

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
