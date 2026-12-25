#!/bin/sh
# Unified build and verification gate for both test and release image flows.
# Both workflows assemble the fixed upstream snapshot first, resolve Go from
# the assembled go.mod, then call this script with VERIFY_SKIP_ASSEMBLE=1.
set -eu

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

TAG="${1:-${UPSTREAM_TAG:-}}"
[ -n "$TAG" ] || { echo "error: missing upstream tag" >&2; exit 2; }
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
EXPECTED_COMMIT="${EXPECTED_UPSTREAM_COMMIT:-}"
if [ -z "$EXPECTED_COMMIT" ]; then
	echo "error: EXPECTED_UPSTREAM_COMMIT is required" >&2
	exit 1
fi
case "$EXPECTED_COMMIT" in
	*[!0-9a-f]*)
	echo "error: invalid EXPECTED_UPSTREAM_COMMIT: $EXPECTED_COMMIT" >&2
	exit 1
	;;
esac
if [ "${#EXPECTED_COMMIT}" -ne 40 ] && [ "${#EXPECTED_COMMIT}" -ne 64 ]; then
	echo "error: invalid EXPECTED_UPSTREAM_COMMIT: $EXPECTED_COMMIT" >&2
	exit 1
fi
if [ -n "${UPSTREAM_TAG:-}" ] && [ "$UPSTREAM_TAG" != "$TAG" ]; then
	echo "error: UPSTREAM_TAG=$UPSTREAM_TAG does not match verify tag $TAG" >&2
	exit 1
fi
if [ -n "${UPSTREAM_COMMIT:-}" ] && [ "$UPSTREAM_COMMIT" != "$EXPECTED_COMMIT" ]; then
	echo "error: UPSTREAM_COMMIT=$UPSTREAM_COMMIT does not match EXPECTED_UPSTREAM_COMMIT=$EXPECTED_COMMIT" >&2
	exit 1
fi
export GOPROXY="${GOPROXY:-https://goproxy.cn,direct}"
# CI default keeps module checksum verification enabled. Offline/local runs may
# override GOSUMDB=off explicitly instead of weakening the default gate.
export GOSUMDB="${GOSUMDB:-sum.golang.org}"

# Offline helper tests must not inherit build identity exported by CI
# (GITHUB_ENV). They also sanitize this internally; pass a clean env here so
# standalone runs and verify.sh behave identically.
run_isolated() {
	env -u UPSTREAM_TAG -u UPSTREAM_COMMIT -u EXPECTED_UPSTREAM_COMMIT \
		-u REQUIRE_EXPECTED_UPSTREAM_COMMIT -u EXPECTED_GO_VERSION \
		-u UPSTREAM_LOCAL -u UPSTREAM_REPO -u VERIFY_SKIP_ASSEMBLE \
		-u RELEASE_TAG -u PROJECT_SOURCE -u PROJECT_SHA -u PROJECT_VERSION \
		-u IMAGE_NAME -u CANDIDATE_VERSION -u CANDIDATE_TAG -u CANDIDATE_VERSION_INPUT \
		-u BUILD_MANIFEST_SHA256 -u BINARY_SHA256 -u CLOUDFLARED_IMAGE \
		-u EXPECTED_MANIFEST_SHA256 -u EXPECTED_BINARY_SHA256 -u EXPECTED_BASE_IMAGE \
		-u EXPECTED_GITHUB_REF \
		"$@"
}

echo "== file size =="
go run ./scripts/filesize/main.go

echo "== decision register =="
./scripts/check-decisions.sh

echo "== CI helper tests =="
run_isolated sh ./scripts/test-ci-scripts.sh
run_isolated sh ./scripts/test-ci-upstream-selection.sh
run_isolated sh ./scripts/test-ci-build-flow.sh
run_isolated sh ./scripts/test-ci-release-workflow.sh
run_isolated sh ./scripts/test-ci-release-latest-guard.sh
run_isolated sh ./scripts/test-ci-upstream-watch.sh
run_isolated sh ./scripts/test-ci-ai-gate.sh
run_isolated sh ./scripts/test-ci-ai-evidence.sh
run_isolated sh ./scripts/test-ci-pipeline.sh
run_isolated sh ./scripts/test-ci-resolve-release.sh

echo "== helper Go tests =="
go test -count=1 scripts/buildmanifest/main.go scripts/buildmanifest/strictjson.go scripts/buildmanifest/main_test.go
go test -count=1 scripts/imageidentity/main.go scripts/imageidentity/main_test.go
go test -count=1 \
	scripts/decisioncheck/main.go \
	scripts/decisioncheck/model.go \
	scripts/decisioncheck/parse.go \
	scripts/decisioncheck/markdown.go \
	scripts/decisioncheck/validate.go \
	scripts/decisioncheck/checks.go \
	scripts/decisioncheck/main_test.go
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
	GOT="$(git -C ".build/$TAG" rev-parse HEAD 2>/dev/null || true)"
	if [ "$(git -C ".build/$TAG" cat-file -t "$GOT" 2>/dev/null || true)" != "commit" ]; then
		echo "error: preassembled HEAD $GOT is not a commit object" >&2
		exit 1
	fi
	if [ "$GOT" != "$EXPECTED_COMMIT" ]; then
		echo "error: preassembled commit $GOT does not match expected $EXPECTED_COMMIT" >&2
		exit 1
	fi
else
	echo "== assemble $TAG =="
	./scripts/assemble.sh "$TAG"
fi

echo "== assembled snapshot =="
./scripts/check-assembled-snapshot.sh "$TAG"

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
