#!/bin/sh
# Offline tests for the unified pipeline: snapshot, Dockerfile, resolve-base-image and drift gate.
set -eu
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"
TMP="$(mktemp -d "${TMPDIR:-/tmp}/cfc-build-flow.XXXXXX")"
cleanup() { rm -rf "$TMP"; }
trap cleanup EXIT INT TERM
fail=0
ok() { printf 'ok - %s\n' "$1"; }
bad() { printf 'not ok - %s\n' "$1" >&2; fail=1; }
field() { printf '%s\n' "$1" | awk -F= -v k="$2" '$1==k{print $2; exit}'; }
has_literal_go_version() {
	lines="$(grep -E '^[[:space:]]*go-version:' "$1" || true)"
	[ -n "$lines" ] || return 1
	printf '%s\n' "$lines" | grep -Evq '^[[:space:]]*go-version:[[:space:]]*\$\{\{[^{}]+\}\}[[:space:]]*$'
}
init_repo() {
	git init -q "$1"
	git -C "$1" config user.email t@example.com
	git -C "$1" config user.name t
	printf 'x\n' > "$1/f"
	git -C "$1" add f
	git -C "$1" commit -qm c1
}
extract_run() {
	awk -v want="$1" '
		$0 ~ "^      - name: " { if (on && run) exit; name=$0; sub(/^      - name: /, "", name); on=(name==want); run=0; next }
		on && $0 == "        run: |" { run=1; next }
		!run && on && /^        run: / { sub(/^        run: /, "", $0); print; exit }
		run && /^          / { sub(/^          /, "", $0); print }
	' "$2"
}
TW="$ROOT/.github/workflows/pipeline.yml"
RW="$ROOT/.github/workflows/release-image.yml"
VERIFY="$ROOT/scripts/verify.sh"
GO_RESOLVER="$ROOT/scripts/resolve-go-version.sh"
PROJECT_VERSION_SCRIPT="$ROOT/scripts/project-version.sh"
job_block() {
	awk -v job="$1" '
		/^jobs:/ { in_jobs=1; next } in_jobs && $0 == "  " job ":" { p=1; next }
		p && /^  [^[:space:]]/ { exit }
		p { print }
	' "$2"
}
if grep -q 'Use fixed precheck upstream snapshot' "$TW" && grep -q 'PRECHECK_TAG: ${{ needs.precheck.outputs.upstream_tag }}' "$TW" && grep -q 'PRECHECK_COMMIT: ${{ needs.precheck.outputs.upstream_commit }}' "$TW" && grep -Fq './scripts/detect-upstream.sh' "$ROOT/scripts/pipeline-precheck.sh" && ! grep -q 'upstream.lock' "$TW"; then
	ok "pipeline workflow: upstream snapshot resolved once in precheck and reused by verify"
else
	bad "pipeline workflow: upstream snapshot source is not a single precheck snapshot"
fi
if grep -q 'EXPECTED_UPSTREAM_COMMIT' "$TW" && grep -q 'REQUIRE_EXPECTED_UPSTREAM_COMMIT=1' "$TW" && grep -q 'Confirm assembled commit matches detected commit' "$TW"; then
	ok "verify job: detected commit is enforced on assemble and verified"
else
	bad "verify job: detected commit gate missing"
fi
if grep -q 'image-identity.sh resolve-base-image --tag "\$UPSTREAM_TAG"' "$TW" && grep -q -- '--build-arg CLOUDFLARED_IMAGE="$CLOUDFLARED_IMAGE"' "$TW" && ! grep -q 'docker inspect --format .{{index .RepoDigests 0}}.' "$TW"; then
	ok "verify/publish jobs: base image resolves through validated helper and is passed to build"
else
	bad "verify/publish jobs: base image resolution/build arg contract incomplete"
fi
if grep -q 'built tag=\$UPSTREAM_TAG commit=\$UPSTREAM_SHA' "$ROOT/scripts/ci/check-upstream-drift.sh" && grep -Fq -- '- upstream commit: \`$UPSTREAM_SHA\`' "$TW" && ! grep -Fq -- '- upstream commit: \`$UPSTREAM_COMMIT\`' "$TW"; then
	ok "publish jobs: pre-push drift check uses exported upstream identity"
else
	bad "publish jobs: pre-push drift check uses unavailable/ambiguous upstream commit variable"
fi
if grep -q '^ARG CLOUDFLARED_IMAGE$' "$ROOT/Dockerfile" && ! grep -Eq '^[[:space:]]*ARG[[:space:]]+CLOUDFLARED_IMAGE=' "$ROOT/Dockerfile" && grep -q '^FROM \${CLOUDFLARED_IMAGE}$' "$ROOT/Dockerfile"; then
	ok "Dockerfile: CLOUDFLARED_IMAGE has no default and is required"
else
	bad "Dockerfile: CLOUDFLARED_IMAGE still has a default or is not required"
fi
if grep -Fq 'ARG PROJECT_VERSION=unknown' "$ROOT/Dockerfile" && grep -Fq 'org.opencontainers.image.version="${PROJECT_VERSION}"' "$ROOT/Dockerfile" && grep -Fq 'io.cloudflared-cache.project.version="${PROJECT_VERSION}"' "$ROOT/Dockerfile" && grep -Fq 'io.cloudflared-cache.upstream.tag="${UPSTREAM_TAG}"' "$ROOT/Dockerfile" && ! grep -Fq 'ARG VERSION=' "$ROOT/Dockerfile"; then
	ok "Dockerfile: project version and upstream version are independent OCI labels"
else
	bad "Dockerfile: project/upstream version labels or args are incorrect"
fi
if grep -q 'needs: \[precheck, verify, ai-gate\]' "$TW" && grep -q 'group: ghcr-test-push' "$TW" && grep -q "steps.drift.outputs.should_push == 'true' && steps.tip.outputs.ok == 'true'" "$TW" && grep -q 'verify.sh "\$UPSTREAM_TAG"' "$TW" && grep -q 'test-ci-build-flow.sh' "$VERIFY"; then
	ok "publish job: verify gates publish; serialized push requires drift and tip checks"
else
	bad "publish job: publish gating/concurrency/drift checks incomplete"
fi
tw_events_of() {
	awk '/^on:/{p=1;next} p && /^permissions:/{exit} p' "$1" |
		awk '/^  [^[:space:]][^:]*:/{k=$0; sub(/^  /,"",k); sub(/:.*/,"",k); print k}' |
		sort | tr '\n' ',' | sed 's/,$//'
}
tw_push_branches_of() {
	awk '/^on:/{p=1;next} p && /^permissions:/{exit} p' "$1" |
		awk '/^  push:/{p=1;next} p && /^  [^[:space:]]/{exit} p' |
		sed -n 's/^[[:space:]]*- //p' | tr '\n' ',' | sed 's/,$//'
}
# --- pipeline triggers and publish gate: push main only builds :test ---
tw_events="$(tw_events_of "$TW")"
tw_push_branches="$(tw_push_branches_of "$TW")"
publish_block="$(job_block publish "$TW")"
if [ "$tw_events" = "pull_request,push,release,schedule,workflow_dispatch" ] && [ "$tw_push_branches" = "main" ] &&
	! printf '%s\n' "$publish_block" | grep -qi 'schedule' &&
	printf '%s\n' "$publish_block" | grep -Fq -- '-t "${IMAGE_NAME}:test"' &&
	! printf '%s\n' "$publish_block" | grep -q ':latest'; then
	ok "pipeline workflow: push(main)/PR/release/dispatch/schedule triggers; test publish never runs on schedule or writes latest"
else
	bad "pipeline workflow: unexpected triggers $tw_events push_branches=$tw_push_branches or test channel boundary invalid"
fi
cat > "$TMP/tw-hyphen.yml" <<'EOF'
on:
  push:
    branches:
      - main
  pull_request:
  workflow_dispatch:
  custom-event:
permissions:
  contents: read
EOF
tw_hyphen_events="$(tw_events_of "$TMP/tw-hyphen.yml")"
if [ "$tw_hyphen_events" != "pull_request,push,workflow_dispatch" ] && printf '%s\n' "$tw_hyphen_events" | tr ',' '\n' | grep -qx 'custom-event'; then
	ok "trigger parser: hyphenated event key is detected and rejected by the event-set check"
else
	bad "trigger parser: hyphenated event key missed: $tw_hyphen_events"
fi
publish_if="$(awk '
	$0 == "  publish:" { injob=1; next }
	injob && /^  [^[:space:]]/ { exit }
	injob && /^    if: \|/ { cap=1; next }
	cap && /^    [^[:space:]]/ { exit }
	cap && /^      / { sub(/^      /, "", $0); print }
' "$TW")"
publish_expr="$(printf '%s\n' "$publish_if" | tr '\n' ' ' | sed "s/needs\.precheck\.outputs\.publish_target == 'test'/1/g; s/needs\.precheck\.outputs\.need_build == 'true'/1/g; s/github\.event_name/name/g; s/github\.ref/ref/g; s/'/\"/g")"
publish_awk="$TMP/publish-if.awk"
printf 'BEGIN { if (%s) { exit 0 } else { exit 1 } }\n' "$publish_expr" > "$publish_awk"
publish_allows() {
	awk -v name="$1" -v ref="$2" -f "$publish_awk"
}
pub_bad=""
publish_allows push refs/heads/main || pub_bad="${pub_bad} push-main-rejected"
publish_allows workflow_dispatch refs/heads/main || pub_bad="${pub_bad} dispatch-main-rejected"
if publish_allows pull_request refs/pull/1/merge; then pub_bad="${pub_bad} pull_request-allowed"; fi
if publish_allows schedule refs/heads/main; then pub_bad="${pub_bad} schedule-allowed"; fi
if publish_allows workflow_dispatch refs/heads/feature; then pub_bad="${pub_bad} non-main-dispatch-allowed"; fi
if [ -z "$pub_bad" ] && ! printf '%s' "$publish_if" | grep -Eq '\bschedule\b' && printf '%s' "$publish_if" | grep -Fq "github.event_name != 'pull_request'"; then
	ok "test workflow: publish condition allows only push / main dispatch, never pull_request or schedule"
else
	bad "test workflow: publish condition invalid:${pub_bad}"
fi
awk '/^      - name: Use fixed precheck upstream snapshot/{d=NR} /^      - name: Assemble, verify, and gate/{a=NR} /^      - name: Resolve official base image by digest/{b=NR} /^      - name: Write build input manifest \(pending\)/{m=NR} /^      - name: Re-check upstream for drift before push/{r=NR} END{exit !(d&&a&&b&&m&&r&&d<a&&a<b&&b<m&&m<r)}' "$TW" || bad "pipeline: version/base/manifest/push step order not fail-closed"
if grep -Fq 'Resolve required Go version' "$TW" && grep -Fq './scripts/resolve-go-version.sh "$UPSTREAM_TAG"' "$TW" && grep -Fq 'go-version: ${{ steps.go.outputs.version }}' "$TW" && grep -Fq 'go-version: ${{ needs.verify.outputs.go_version }}' "$TW" && ! has_literal_go_version "$TW" && [ "$(grep -Fc -- '-expect-go-version "$EXPECTED_GO_VERSION"' "$TW")" = 3 ]; then
	ok "test workflow: Go version comes from assembled go.mod and reaches setup-go/buildmanifest"
else
	bad "test workflow: Go version resolution/buildmanifest contract incomplete"
fi
CW="$TW"
if ! grep -q 'upstream_version' "$CW" && ! grep -q 'REQUESTED_UPSTREAM_VERSION' "$CW" && grep -Fq 'PRECHECK_TAG: ${{ needs.precheck.outputs.upstream_tag }}' "$CW" && grep -Fq 'pipeline-precheck.sh' "$CW" && grep -Fq './scripts/detect-upstream.sh' "$ROOT/scripts/pipeline-precheck.sh"; then
	ok "pipeline: always uses single precheck detect-upstream snapshot without manual version input"
else
	bad "pipeline: upstream input/selection contract incomplete"
fi
if grep -Fq 'EXPECTED_UPSTREAM_COMMIT=${{ steps.upstream.outputs.commit }}' "$CW" &&
	grep -Fq 'REQUIRE_EXPECTED_UPSTREAM_COMMIT=1' "$CW" &&
	grep -Fq './scripts/assemble.sh "$UPSTREAM_TAG"' "$CW" &&
	grep -Fq './scripts/resolve-go-version.sh "$UPSTREAM_TAG"' "$CW" &&
	grep -Fq 'go-version: ${{ steps.go.outputs.version }}' "$CW" &&
	grep -Fq 'go-version: ${{ needs.verify.outputs.go_version }}' "$CW" &&
	! has_literal_go_version "$CW" &&
	[ "$(grep -Fc -- '-expect-go-version "$EXPECTED_GO_VERSION"' "$CW")" = 3 ] &&
	grep -Fq 'VERIFY_SKIP_ASSEMBLE: "1"' "$CW" &&
	grep -Fq './scripts/verify.sh "$UPSTREAM_TAG"' "$CW" &&
	grep -Fq 'git -C ".build/$UPSTREAM_TAG" rev-parse HEAD' "$CW" &&
	grep -Fq './scripts/image-identity.sh resolve-base-image --tag "$UPSTREAM_TAG"' "$CW" &&
	grep -Fq 'go run ./scripts/buildmanifest/main.go ./scripts/buildmanifest/strictjson.go write' "$CW" &&
	grep -Fq 'go run ./scripts/buildmanifest/main.go ./scripts/buildmanifest/strictjson.go finalize' "$CW" &&
	grep -Fq 'go run ./scripts/buildmanifest/main.go ./scripts/buildmanifest/strictjson.go verify' "$CW"; then ok "candidate workflow: fixed upstream snapshot, dynamic Go, unified verify gate and buildmanifest lifecycle"; else bad "candidate workflow: unified verify/build-input contract incomplete"; fi
if [ "$(grep -Fc -- 'name: pipeline-build' "$CW")" = 4 ] &&
	grep -Fq 'manifest_sha256: ${{ steps.identity.outputs.manifest_sha256 }}' "$CW" &&
	grep -Fq 'binary_sha256: ${{ steps.identity.outputs.binary_sha256 }}' "$CW" &&
	grep -Fq 'base_image: ${{ steps.identity.outputs.base_image }}' "$CW" &&
	grep -Fq 'go_version: ${{ steps.go.outputs.version }}' "$CW" &&
	grep -Fq 'candidate_version: ${{ steps.candidate.outputs.candidate_version }}' "$CW" &&
	grep -Fq 'candidate_tag: ${{ steps.candidate.outputs.candidate_tag }}' "$CW" &&
	grep -Fq 'EXPECTED_MANIFEST_SHA256: ${{ needs.verify.outputs.manifest_sha256 }}' "$CW" &&
	grep -Fq 'EXPECTED_BINARY_SHA256: ${{ needs.verify.outputs.binary_sha256 }}' "$CW" &&
	grep -Fq 'EXPECTED_BASE_IMAGE: ${{ needs.verify.outputs.base_image }}' "$CW"; then
	ok "candidate workflow: build artifact and candidate publish identity are bound across jobs"
else
	bad "candidate workflow: cross-job artifact/identity binding incomplete"
fi
awk '
	/^jobs:$/ { jobs=1; next }
	jobs && /^  verify:$/ { inv=1; next }
	inv && /^  [^[:space:]]/ { exit }
	inv && /^      - name: / {
		name=$0; sub(/^      - name: /, "", name); l=NR
		if (name == "Use fixed precheck upstream snapshot") d=l
		else if (name == "Export fixed build identity") e=l
		else if (name == "Assemble upstream snapshot") a=l
		else if (name == "Resolve required Go version") g=l
		else if (name == "Assemble, verify, and gate") v=l
		else if (name == "Confirm assembled commit matches detected commit") c=l
		else if (name == "Resolve official base image by digest") b=l
		else if (name == "Write build input manifest (pending)") w=l
		else if (name == "Build linux/amd64 binary") bl=l
		else if (name == "Finalize build input manifest") f=l
		else if (name == "Verify build input manifest") fv=l
		else if (name == "Validate identity and export verified manifest metadata") id=l
		else if (name == "Upload candidate build") up=l
	}
	END { exit !(d && e && a && g && v && c && b && w && bl && f && fv && id && up && d < e && e < a && a < g && g < v && v < c && c < b && b < w && w < bl && bl < f && f < fv && fv < id && id < up) }
' "$CW" || bad "candidate workflow: verify/build/manifest/identity/upload order not fail-closed"
if grep -A12 'name: Precheck pipeline mode and upstream state' "$TW" | grep -Fq 'GH_TOKEN: ${{ secrets.GITHUB_TOKEN }}' && grep -A3 'name: Re-check upstream for drift before push' "$TW" | grep -Fq 'GH_TOKEN: ${{ secrets.GITHUB_TOKEN }}'; then
	ok "pipeline workflow: precheck and drift queries authenticate GitHub Releases API access"
else
	bad "pipeline workflow: upstream GitHub Releases API token missing"
fi
if ! grep -q 'upstream.lock' "$VERIFY" && grep -Fq 'EXPECTED_UPSTREAM_COMMIT is required' "$VERIFY"; then
	ok "verify.sh: requires explicit upstream snapshot and never selects from upstream.lock"
else
	bad "verify.sh: upstream snapshot source contract incomplete"
fi
if grep -Fq './scripts/verify.sh "$UPSTREAM_TAG"' "$TW" && grep -Fq './scripts/verify.sh "$UPSTREAM_TAG"' "$RW" && grep -Fq 'check-decisions.sh' "$VERIFY" && grep -Fq 'test-ci-scripts.sh' "$VERIFY" && grep -Fq 'test-ci-upstream-selection.sh' "$VERIFY" && grep -Fq 'test-ci-build-flow.sh' "$VERIFY" && grep -Fq 'filesize/main.go' "$VERIFY" && grep -Fq 'scripts/buildmanifest/main_test.go' "$VERIFY" && grep -Fq 'scripts/buildmanifest/strictjson.go' "$VERIFY" && grep -Fq 'scripts/imageidentity/main_test.go' "$VERIFY" && grep -Fq 'check-patch-boundary.sh "$TAG"' "$VERIFY" && grep -Fq "go test -count=1 -skip 'TestConcurrentRequestsToSameDst'" "$VERIFY" && grep -Fq 'go test -race -count=1 ./cache/...' "$VERIFY" && grep -Fq 'go vet ./cache/...' "$VERIFY" && grep -Fq 'failed to parse required Go version' "$VERIFY"; then
	ok "verify.sh: unified gate covers file size, decisions, helper tests, patch boundary, tests, race and vet"
else
	bad "verify.sh: unified gate coverage incomplete"
fi
if grep -Fq 'env -u UPSTREAM_TAG' "$VERIFY" && grep -Fq 'run_isolated sh ./scripts/test-ci-upstream-selection.sh' "$VERIFY" && grep -Fq 'check-assembled-snapshot.sh "$TAG"' "$VERIFY"; then
	ok "verify.sh: helper tests run with isolated env and assembled snapshot completeness is checked"
else
	bad "verify.sh: helper env isolation or assembled snapshot completeness check missing"
fi
awk '/== assembled snapshot ==/{s=NR} /^cd "\.build\/\$TAG"/{c=NR} /== build ==/{b=NR} END{exit !(s&&c&&b&&s<c&&c<b)}' "$VERIFY" || bad "verify.sh: assembled snapshot check must run before build/tests"
if grep -Fq 'VERIFY_SKIP_ASSEMBLE: "1"' "$TW" && grep -Fq 'VERIFY_SKIP_ASSEMBLE: "1"' "$RW" && grep -Fq 'Resolve required Go version' "$RW" && grep -Fq './scripts/resolve-go-version.sh "$UPSTREAM_TAG"' "$RW" && grep -Fq 'go-version: ${{ steps.go.outputs.version }}' "$RW" && ! has_literal_go_version "$RW" && [ "$(grep -Fc -- '-expect-go-version "$EXPECTED_GO_VERSION"' "$RW")" = 3 ] && grep -Fq 'net.ipv4.ping_group_range' "$TW" && grep -Fq 'net.ipv4.ping_group_range' "$RW"; then
	ok "release workflow: uses same verify gate and dynamic Go version from assembled go.mod"
else
	bad "release workflow: unified gate or dynamic Go contract incomplete"
fi
if grep -Fq 'image-identity.sh resolve-base-image --tag "$UPSTREAM_TAG"' "$RW" && ! grep -Fq '{{index .RepoDigests 0}}' "$RW" && ! grep -Fq 'go test -count=1 ./cache/...' "$RW" && grep -Fq 'scripts/buildmanifest/strictjson.go' "$TW" && grep -Fq 'scripts/buildmanifest/strictjson.go' "$RW" && grep -Fq 'go run ./scripts/buildmanifest/main.go ./scripts/buildmanifest/strictjson.go finalize' "$RW" && grep -Fq 'go run ./scripts/buildmanifest/main.go ./scripts/buildmanifest/strictjson.go verify' "$RW"; then
	ok "release workflow: validated base image helper and full manifest gates, no cache-only weaker path"
else
	bad "release workflow: base image or manifest gate weaker than test workflow"
fi
top_perms() {
	awk '/^permissions:/{p=1;next} p && /^[^[:space:]]/{exit} p{gsub(/^[[:space:]]+/,""); print}' "$1"
}
job_perms() {
	awk -v job="$2" '/^jobs:/{in_jobs=1; next} !in_jobs{next} $0 == "  " job ":" {b=1; next} b && /^    permissions:/{p=1; next} p && /^    [^[:space:]]/{exit} p{gsub(/^[[:space:]]+/,""); print}' "$1" | sort | tr '\n' ';'
}
if grep -Fq 'HEX="${OUT#CLOUDFLARED_IMAGE=cloudflare/cloudflared@sha256:}"' "$TW" && grep -Fq "'' | *[!0-9a-f]*)" "$TW" && grep -Fq 'if [ "${#HEX}" -ne 64 ]' "$TW" && grep -Fq 'invalid base image digest' "$TW" && grep -Fq 'HEX="${OUT#CLOUDFLARED_IMAGE=cloudflare/cloudflared@sha256:}"' "$RW" && grep -Fq "'' | *[!0-9a-f]*)" "$RW" && grep -Fq 'if [ "${#HEX}" -ne 64 ]' "$RW" && grep -Fq 'invalid base image digest' "$RW"; then
	ok "workflows: strict single-line 64-hex base image output validation"
else
	bad "workflows: base image output validation accepts malformed digest"
fi
if grep -Fq './scripts/project-version.sh' "$TW" && grep -Fq './scripts/project-version.sh' "$RW" && grep -Fq -- '--build-arg PROJECT_VERSION="$PROJECT_VERSION"' "$TW" && grep -Fq -- '--build-arg PROJECT_VERSION="$PROJECT_VERSION"' "$RW" && ! grep -Fq -- '--build-arg VERSION=' "$TW" && ! grep -Fq -- '--build-arg VERSION=' "$RW" && grep -Fq 'manifest project version does not match VERSION' "$TW" && grep -Fq 'manifest project version does not match VERSION' "$RW"; then
	ok "workflows: project version is resolved, verified against manifest, and passed to build"
else
	bad "workflows: project version wiring incomplete"
fi
if grep -Fq 'manifestVersion         = "build-input-manifest-v2"' "$ROOT/scripts/buildmanifest/main.go" && grep -Fq 'manifestVersion         = "build-input-manifest-v2"' "$ROOT/scripts/imageidentity/main.go"; then
	ok "manifest tools: both buildmanifest and imageidentity use build-input-manifest-v2"
else
	bad "manifest tools: manifest v2 constants are inconsistent"
fi
if [ "$(top_perms "$TW")" = "contents: read" ] && [ "$(job_perms "$TW" publish)" = "contents: read;packages: write;" ] &&
	! printf '%s\n' "$publish_block" | grep -q 'contents: write' &&
	! printf '%s\n' "$publish_block" | grep -q 'publish-release' &&
	! printf '%s\n' "$publish_block" | grep -q ':latest' &&
	! printf '%s\n' "$publish_block" | grep -q 'ghcr-release-push' &&
	printf '%s\n' "$publish_block" | grep -q 'group: ghcr-test-push' &&
	printf '%s\n' "$publish_block" | grep -Fq -- '-t "${IMAGE_NAME}:test"'; then
	ok "workflow isolation: test publish only pushes :test; formal writes confined to release job"
else
	bad "workflow isolation: test publish can reach release channel or has wrong permissions"
fi
check_perms="$(job_perms "$RW" check)"
build_perms="$(job_perms "$RW" build)"
if [ "$(top_perms "$RW")" = "contents: read" ] && [ "$check_perms" = "contents: read;packages: read;" ] && [ "$build_perms" = "contents: write;packages: write;" ] && ! grep -q 'ghcr-test-push' "$RW" && ! grep -q ':test' "$RW" && grep -q 'group: ghcr-release-push' "$RW"; then
	ok "workflow isolation: legacy release-image (quarantined) scopes writes to build job and uses separate channel"
else
	bad "workflow isolation: legacy release-image (quarantined) permissions/channel boundary incomplete"
fi
# --- resolve-go-version.sh (fake assembled go.mod) ---
GO_TMP="$TMP/gover"
mkdir -p "$GO_TMP/scripts" "$GO_TMP/.build/2026.12.2"
cp "$GO_RESOLVER" "$GO_TMP/scripts/resolve-go-version.sh"
printf 'module x\n\ngo 1.27.5\n' > "$GO_TMP/.build/2026.12.2/go.mod"
: > "$GO_TMP/out"
: > "$GO_TMP/env"
if (cd "$GO_TMP" && UPSTREAM_TAG=2026.12.2 GITHUB_OUTPUT="$GO_TMP/out" GITHUB_ENV="$GO_TMP/env" sh "$GO_TMP/scripts/resolve-go-version.sh" 2026.12.2) >/dev/null 2>"$GO_TMP/err" && grep -q '^version=1\.27\.5$' "$GO_TMP/out" && grep -q '^EXPECTED_GO_VERSION=go1\.27\.5$' "$GO_TMP/env"; then
	ok "resolve-go-version: version is read from assembled go.mod"
else
	bad "resolve-go-version: resolution failed: $(cat "$GO_TMP/err")"
fi
rm -rf "$GO_TMP/.build/2026.12.2"
if (cd "$GO_TMP" && UPSTREAM_TAG=2026.12.2 GITHUB_OUTPUT="$GO_TMP/out" GITHUB_ENV="$GO_TMP/env" sh "$GO_TMP/scripts/resolve-go-version.sh" 2026.12.2) >/dev/null 2>"$GO_TMP/err"; then
	bad "resolve-go-version: missing assembled go.mod should fail"
else
	ok "resolve-go-version: missing assembled go.mod fails closed"
fi
mkdir -p "$GO_TMP/.build/2026.12.2"
printf 'module x\n\ngo 1.27\n' > "$GO_TMP/.build/2026.12.2/go.mod"
if (cd "$GO_TMP" && UPSTREAM_TAG=2026.12.2 GITHUB_OUTPUT="$GO_TMP/out" GITHUB_ENV="$GO_TMP/env" sh "$GO_TMP/scripts/resolve-go-version.sh" 2026.12.2) >/dev/null 2>"$GO_TMP/err"; then
	bad "resolve-go-version: malformed go directive should fail"
else
	ok "resolve-go-version: malformed go directive fails closed"
fi
if (cd "$GO_TMP" && GITHUB_OUTPUT="$GO_TMP/out" GITHUB_ENV="$GO_TMP/env" sh "$GO_TMP/scripts/resolve-go-version.sh" "../2026.12.2") >/dev/null 2>"$GO_TMP/err"; then
	bad "resolve-go-version: invalid tag path traversal should fail"
else
	ok "resolve-go-version: invalid tag rejected before reading files"
fi
# --- project-version.sh (root VERSION authority) ---
PV_TMP="$TMP/project-version"
mkdir -p "$PV_TMP/scripts"
cp "$PROJECT_VERSION_SCRIPT" "$PV_TMP/scripts/project-version.sh"
printf '0.1.0' > "$PV_TMP/VERSION"
if [ "$("$PV_TMP/scripts/project-version.sh")" = "0.1.0" ]; then
	ok "project-version: accepts valid VERSION without newline"
else
	bad "project-version: valid VERSION without newline rejected"
fi
printf '0.1.0\n' > "$PV_TMP/VERSION"
if [ "$("$PV_TMP/scripts/project-version.sh")" = "0.1.0" ]; then
	ok "project-version: accepts valid VERSION with LF"
else
	bad "project-version: valid VERSION with LF rejected"
fi
printf '0.1.0\r\n' > "$PV_TMP/VERSION"
if [ "$("$PV_TMP/scripts/project-version.sh")" = "0.1.0" ]; then
	ok "project-version: accepts valid VERSION with CRLF"
else
	bad "project-version: valid VERSION with CRLF rejected"
fi
for badver in '0.1' '01.0.0' 'v0.1.0' '0.1.0-rc.1' '0.1.' '0.1.0-extra' ' 0.1.0' '0.1.0 ' '0. 1.0' '0.1.0.1'; do
	printf '%s\n' "$badver" > "$PV_TMP/VERSION"
	if "$PV_TMP/scripts/project-version.sh" >/dev/null 2>&1; then
		bad "project-version: invalid VERSION accepted: $badver"
		break
	fi
done
if "$PV_TMP/scripts/project-version.sh" >/dev/null 2>&1; then
	bad "project-version: invalid VERSION loop unexpectedly passed"
else
	ok "project-version: invalid or suffixed versions rejected"
fi
printf '0.1.\n0\n' > "$PV_TMP/VERSION"
if "$PV_TMP/scripts/project-version.sh" >/dev/null 2>&1; then
	bad "project-version: embedded newline accepted"
else
	ok "project-version: embedded newline rejected"
fi
printf ' 0.1.0' > "$PV_TMP/VERSION"
if "$PV_TMP/scripts/project-version.sh" >/dev/null 2>&1; then
	bad "project-version: leading space without newline accepted"
else
	ok "project-version: leading space without newline rejected"
fi
printf '0.1.0 ' > "$PV_TMP/VERSION"
if "$PV_TMP/scripts/project-version.sh" >/dev/null 2>&1; then
	bad "project-version: trailing space without newline accepted"
else
	ok "project-version: trailing space without newline rejected"
fi
printf '\t0.1.0' > "$PV_TMP/VERSION"
if "$PV_TMP/scripts/project-version.sh" >/dev/null 2>&1; then
	bad "project-version: leading tab without newline accepted"
else
	ok "project-version: leading tab without newline rejected"
fi
printf '0.1.0\t' > "$PV_TMP/VERSION"
if "$PV_TMP/scripts/project-version.sh" >/dev/null 2>&1; then
	bad "project-version: trailing tab without newline accepted"
else
	ok "project-version: trailing tab without newline rejected"
fi
rm -f "$PV_TMP/VERSION"
if "$PV_TMP/scripts/project-version.sh" >/dev/null 2>&1; then
	bad "project-version: missing VERSION should fail"
else
	ok "project-version: missing VERSION fails closed"
fi
# --- resolve-base-image helper (fake docker) ---
BASEBIN="$TMP/basebin"
BASESTATE="$TMP/basestate"
mkdir -p "$BASEBIN" "$BASESTATE"
cat > "$BASEBIN/docker" <<'BASE_DOCKER'
#!/bin/sh
set -eu
state="${FAKE_DOCKER_STATE:?}"
cmd="${1:-}"; shift || true
case "$cmd" in
	pull)
		echo "pull $*" >> "$state/log"
		if [ "${FAKE_PULL_FAIL:-0}" = 1 ]; then echo "fake pull failed" >&2; exit 1; fi
		case "$*" in
			*"--platform linux/amd64"*) ;;
			*) echo "missing --platform linux/amd64" >&2; exit 1 ;;
		esac
		exit 0 ;;
	image)
		[ "${1:-}" = "inspect" ] || exit 1
		shift
		fmt=""; img=""
		while [ $# -gt 0 ]; do
			case "$1" in
				--format) fmt="$2"; shift 2 ;;
				-*) shift ;;
				*) img="$1"; shift ;;
			esac
		done
		key=tag
		case "$img" in *@*) key=digest ;; esac
		case "$fmt" in
			*'{{.Os}}/{{.Architecture}}'*) if [ -f "$state/platform-$key" ]; then cat "$state/platform-$key"; else cat "$state/platform"; fi ;;
			*'.RepoTags'*) cat "$state/repo-tags" ;;
			*'.RepoDigests'*) cat "$state/repo-digests" ;;
			*'{{.Id}}'*) if [ -f "$state/id-$key" ]; then cat "$state/id-$key"; else cat "$state/id"; fi ;;
			*) echo "fake docker: unsupported inspect format: $fmt" >&2; exit 1 ;;
		esac ;;
	*) echo "fake docker: unsupported command: $cmd" >&2; exit 1 ;;
esac
BASE_DOCKER
chmod +x "$BASEBIN/docker"
write_base_state() {
	d="$1"; tag="$2"; digest="$3"; id="$4"
	rm -rf "$d"; mkdir -p "$d"
	printf 'linux/amd64\n' > "$d/platform"
	printf 'linux/amd64\n' > "$d/platform-tag"
	printf 'linux/amd64\n' > "$d/platform-digest"
	printf 'cloudflare/cloudflared:%s\n' "$tag" > "$d/repo-tags"
	printf 'cloudflare/cloudflared@%s\n' "$digest" > "$d/repo-digests"
	printf '%s\n' "$id" > "$d/id"
	cp "$d/id" "$d/id-tag"
	cp "$d/id" "$d/id-digest"
}
run_resolve_base_image() {
	PATH="$BASEBIN:$PATH" FAKE_DOCKER_STATE="$BASESTATE" "$ROOT/scripts/image-identity.sh" resolve-base-image "$@"
}
DIG_A="$(printf '%064s' '' | tr ' ' a)"
DIG_B="$(printf '%064s' '' | tr ' ' b)"
IMG_ID="sha256:$(printf '%064s' '' | tr ' ' c)"
write_base_state "$BASESTATE" 2026.12.2 "sha256:$DIG_A" "$IMG_ID"
if out="$(run_resolve_base_image --tag 2026.12.2 2>"$TMP/resolve.err")" && [ "$out" = "CLOUDFLARED_IMAGE=cloudflare/cloudflared@sha256:$DIG_A" ] && grep -q '^pull --platform linux/amd64 cloudflare/cloudflared:2026.12.2$' "$BASESTATE/log"; then
	ok "resolve-base-image: accepts linux/amd64 official RepoDigest and outputs build env"
else
	bad "resolve-base-image: valid fixture failed: $(cat "$TMP/resolve.err")"
fi
write_base_state "$BASESTATE" 2026.12.2 "sha256:$DIG_A" "$IMG_ID"
printf 'linux/arm64\n' > "$BASESTATE/platform-tag"
if run_resolve_base_image --tag 2026.12.2 >/dev/null 2>"$TMP/resolve.err" && grep -q 'platform must be linux/amd64' "$TMP/resolve.err"; then
	bad "resolve-base-image: non-linux/amd64 platform accepted"
else
	if grep -q 'platform must be linux/amd64' "$TMP/resolve.err"; then ok "resolve-base-image: non-linux/amd64 platform rejected"; else bad "resolve-base-image: platform rejection reason wrong: $(cat "$TMP/resolve.err")"; fi
fi
write_base_state "$BASESTATE" 2026.12.2 "sha256:$DIG_A" "$IMG_ID"
printf 'cloudflare/cloudflared:2026.12.2@sha256:%s\n' "$DIG_A" > "$BASESTATE/repo-digests"
if run_resolve_base_image --tag 2026.12.2 >/dev/null 2>"$TMP/resolve.err" && grep -q 'expected exactly one official base image RepoDigest' "$TMP/resolve.err"; then
	bad "resolve-base-image: repo:tag@digest accepted"
else
	if grep -q 'expected exactly one official base image RepoDigest' "$TMP/resolve.err"; then ok "resolve-base-image: repo:tag@digest rejected"; else bad "resolve-base-image: tag@digest rejection reason wrong: $(cat "$TMP/resolve.err")"; fi
fi
write_base_state "$BASESTATE" 2026.12.2 "sha256:$DIG_A" "$IMG_ID"
: > "$BASESTATE/repo-digests"
if run_resolve_base_image --tag 2026.12.2 >/dev/null 2>"$TMP/resolve.err" && grep -q 'expected exactly one official base image RepoDigest' "$TMP/resolve.err"; then
	bad "resolve-base-image: missing RepoDigest accepted"
else
	if grep -q 'expected exactly one official base image RepoDigest' "$TMP/resolve.err"; then ok "resolve-base-image: missing RepoDigest rejected"; else bad "resolve-base-image: missing digest rejection reason wrong: $(cat "$TMP/resolve.err")"; fi
fi
write_base_state "$BASESTATE" 2026.12.2 "sha256:$DIG_A" "$IMG_ID"
printf 'cloudflare/cloudflared:2026.12.0\n' > "$BASESTATE/repo-tags"
if run_resolve_base_image --tag 2026.12.2 >/dev/null 2>"$TMP/resolve.err" && grep -q 'does not expose expected tag' "$TMP/resolve.err"; then
	bad "resolve-base-image: mismatched RepoTag accepted"
else
	if grep -q 'does not expose expected tag' "$TMP/resolve.err"; then ok "resolve-base-image: mismatched RepoTag rejected"; else bad "resolve-base-image: RepoTag rejection reason wrong: $(cat "$TMP/resolve.err")"; fi
fi
write_base_state "$BASESTATE" 2026.12.2 "sha256:$DIG_A" "$IMG_ID"
printf 'cloudflare/cloudflared@sha256:%s\ncloudflare/cloudflared@sha256:%s\n' "$DIG_A" "$DIG_B" > "$BASESTATE/repo-digests"
if run_resolve_base_image --tag 2026.12.2 >/dev/null 2>"$TMP/resolve.err" && grep -q 'multiple different official base image RepoDigests' "$TMP/resolve.err"; then
	bad "resolve-base-image: multiple different official digests accepted"
else
	if grep -q 'multiple different official base image RepoDigests' "$TMP/resolve.err"; then ok "resolve-base-image: multiple different official digests rejected"; else bad "resolve-base-image: multiple digest rejection reason wrong: $(cat "$TMP/resolve.err")"; fi
fi
write_base_state "$BASESTATE" 2026.12.2 "sha256:$DIG_A" "$IMG_ID"
printf 'sha256:%s\n' "$DIG_B" > "$BASESTATE/id-digest"
if run_resolve_base_image --tag 2026.12.2 >/dev/null 2>"$TMP/resolve.err" && grep -q 'does not resolve to the pulled tag image' "$TMP/resolve.err"; then
	bad "resolve-base-image: digest reference pointing to different image accepted"
else
	if grep -q 'does not resolve to the pulled tag image' "$TMP/resolve.err"; then ok "resolve-base-image: digest reference must match pulled tag image"; else bad "resolve-base-image: digest id mismatch reason wrong: $(cat "$TMP/resolve.err")"; fi
fi
# --- detect-upstream drift reporting and test-image pre-push drift gate ---
DETECT_GH="$TMP/detect-gh"
mkdir -p "$DETECT_GH"
cat > "$DETECT_GH/gh" <<'DETECT_GH_FAKE'
#!/bin/sh
set -eu
[ "${1:-}" = "api" ] || exit 1
printf '%b\n' "${FAKE_RELEASES:?}"
DETECT_GH_FAKE
chmod +x "$DETECT_GH/gh"
R="$TMP/drift"; init_repo "$R"; git -C "$R" tag 2026.12.9
out="$(PATH="$DETECT_GH:$PATH" FAKE_RELEASES='2026.12.9	false	false	2026-12-19T00:00:00Z' UPSTREAM_REPO="$R" "$ROOT/scripts/detect-upstream.sh")"
if [ "$(field "$out" tag)" = "2026.12.9" ] && [ "$(field "$out" changed)" = "true" ]; then
	ok "detect: latest differing from upstream.lock reports changed=true"
else
	bad "detect: expected changed=true for newer tag (got $(field "$out" changed))"
fi
TW_DRIFT="$TMP/test-drift"
mkdir -p "$TW_DRIFT/scripts/ci"
cp "$ROOT/scripts/ci/check-upstream-drift.sh" "$TW_DRIFT/scripts/ci/check-upstream-drift.sh"
chmod +x "$TW_DRIFT/scripts/ci/check-upstream-drift.sh"
extract_run "Re-check upstream for drift before push" "$TW" > "$TW_DRIFT/drift.sh"
cat > "$TW_DRIFT/scripts/detect-upstream.sh" <<'DRIFT_FAKE'
#!/bin/sh
printf '%s\n' "${FAKE_DETECT_OUT:?}"
DRIFT_FAKE
chmod +x "$TW_DRIFT/scripts/detect-upstream.sh" "$TW_DRIFT/scripts/ci/check-upstream-drift.sh"
run_drift_step() {
	: > "$TW_DRIFT/out"
	(cd "$TW_DRIFT" && GITHUB_OUTPUT="$TW_DRIFT/out" UPSTREAM_TAG="$1" UPSTREAM_SHA="$2" \
		FAKE_DETECT_OUT="$3" sh drift.sh) >/dev/null 2>"$TW_DRIFT/err"
}
if run_drift_step 2026.12.0 aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa "tag=2026.12.2
commit=bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb
changed=true" && grep -q '^should_push=false$' "$TW_DRIFT/out"; then
	ok "test workflow: pre-push drift check skips when upstream moved"
else
	bad "test workflow: pre-push drift check failed to skip moved upstream: $(cat "$TW_DRIFT/err")"
fi
if run_drift_step 2026.12.0 aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa "tag=2026.12.0
commit=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
changed=false" && grep -q '^should_push=true$' "$TW_DRIFT/out"; then
	ok "test workflow: pre-push drift check allows matching upstream"
else
	bad "test workflow: pre-push drift check failed for matching upstream: $(cat "$TW_DRIFT/err")"
fi
# --- check-assembled-snapshot.sh: completeness beyond HEAD (cache + applied patches) ---
SNAP="$TMP/snapshot"
mkdir -p "$SNAP/scripts" "$SNAP/patches" "$SNAP/cache" "$SNAP/.build/2026.12.0/proxy"
cp "$ROOT/scripts/check-assembled-snapshot.sh" "$SNAP/scripts/"
printf 'package cache\n' > "$SNAP/cache/engine.go"
printf 'a\n' > "$SNAP/.build/2026.12.0/proxy/proxy.go"
git init -q "$SNAP/.build/2026.12.0"
git -C "$SNAP/.build/2026.12.0" config user.email t@example.com
git -C "$SNAP/.build/2026.12.0" config user.name t
git -C "$SNAP/.build/2026.12.0" add proxy/proxy.go
git -C "$SNAP/.build/2026.12.0" commit -qm upstream
SNAP_SHA="$(git -C "$SNAP/.build/2026.12.0" rev-parse HEAD)"
cat > "$SNAP/patches/0001-proxy.patch" <<'SNAP_PATCH'
diff --git a/proxy/proxy.go b/proxy/proxy.go
--- a/proxy/proxy.go
+++ b/proxy/proxy.go
@@ -1 +1 @@
-a
+b
SNAP_PATCH
printf '0001-proxy.patch\n' > "$SNAP/patches/series"
git -C "$SNAP/.build/2026.12.0" apply --index "$SNAP/patches/0001-proxy.patch"
cp -a "$SNAP/cache" "$SNAP/.build/2026.12.0/cache"
snapshot_run() {
	EXPECTED_UPSTREAM_COMMIT="$1" sh "$SNAP/scripts/check-assembled-snapshot.sh" 2026.12.0 >"$TMP/snapshot.out" 2>"$TMP/snapshot.err"
}
if snapshot_run "$SNAP_SHA" && grep -q 'assembled snapshot OK' "$TMP/snapshot.out"; then
	ok "snapshot: complete patched assembly with cache passes"
else
	bad "snapshot: complete assembly rejected: $(cat "$TMP/snapshot.out" "$TMP/snapshot.err")"
fi
if snapshot_run 0000000000000000000000000000000000000000; then
	bad "snapshot: wrong expected commit accepted"
else
	ok "snapshot: wrong expected commit rejected"
fi
rm -rf "$SNAP/.build/2026.12.0/cache"
if snapshot_run "$SNAP_SHA"; then
	bad "snapshot: missing assembled cache/ accepted"
elif ! grep -q 'cache' "$TMP/snapshot.out" "$TMP/snapshot.err"; then
	bad "snapshot: missing cache rejection reason wrong"
else
	ok "snapshot: missing assembled cache/ rejected"
fi
cp -a "$SNAP/cache" "$SNAP/.build/2026.12.0/cache"
printf 'tampered\n' >> "$SNAP/.build/2026.12.0/cache/engine.go"
if snapshot_run "$SNAP_SHA"; then
	bad "snapshot: modified assembled cache/ accepted"
else
	ok "snapshot: modified assembled cache/ rejected"
fi
rm -rf "$SNAP/.build/2026.12.0/cache"
cp -a "$SNAP/cache" "$SNAP/.build/2026.12.0/cache"
git -C "$SNAP/.build/2026.12.0" reset -q --hard HEAD
if snapshot_run "$SNAP_SHA"; then
	bad "snapshot: unapplied patch accepted"
elif ! grep -q 'patch not applied' "$TMP/snapshot.out" "$TMP/snapshot.err"; then
	bad "snapshot: unapplied patch rejection reason wrong"
else
	ok "snapshot: unapplied patch rejected"
fi
rm -rf "$SNAP/.build/2026.12.0/cache"
if snapshot_run "$SNAP_SHA"; then
	bad "snapshot: bare upstream clone accepted"
else
	ok "snapshot: bare upstream clone rejected"
fi
# --- check-assembled-snapshot.sh: dependent multi-patch chain in temp copy ---
MULTI="$TMP/snapshot-multi"
mkdir -p "$MULTI/scripts" "$MULTI/patches" "$MULTI/cache" "$MULTI/.build/2026.12.0/proxy"
cp "$ROOT/scripts/check-assembled-snapshot.sh" "$MULTI/scripts/"
printf 'package cache\n' > "$MULTI/cache/engine.go"
printf 'a\n' > "$MULTI/.build/2026.12.0/proxy/proxy.go"
git init -q "$MULTI/.build/2026.12.0"
git -C "$MULTI/.build/2026.12.0" config user.email t@example.com
git -C "$MULTI/.build/2026.12.0" config user.name t
git -C "$MULTI/.build/2026.12.0" add proxy/proxy.go
git -C "$MULTI/.build/2026.12.0" commit -qm upstream
MULTI_SHA="$(git -C "$MULTI/.build/2026.12.0" rev-parse HEAD)"
cat > "$MULTI/patches/0001-first.patch" <<'MULTI_FIRST'
diff --git a/proxy/proxy.go b/proxy/proxy.go
--- a/proxy/proxy.go
+++ b/proxy/proxy.go
@@ -1 +1 @@
-a
+b
MULTI_FIRST
cat > "$MULTI/patches/0002-second.patch" <<'MULTI_SECOND'
diff --git a/proxy/proxy.go b/proxy/proxy.go
--- a/proxy/proxy.go
+++ b/proxy/proxy.go
@@ -1 +1 @@
-b
+c
MULTI_SECOND
printf '0001-first.patch\n0002-second.patch\n' > "$MULTI/patches/series"
git -C "$MULTI/.build/2026.12.0" apply --index "$MULTI/patches/0001-first.patch"
git -C "$MULTI/.build/2026.12.0" apply --index "$MULTI/patches/0002-second.patch"
cp -a "$MULTI/cache" "$MULTI/.build/2026.12.0/cache"
multi_run() {
	EXPECTED_UPSTREAM_COMMIT="$MULTI_SHA" sh "$MULTI/scripts/check-assembled-snapshot.sh" 2026.12.0 >"$TMP/multi.out" 2>"$TMP/multi.err"
}
multi_state() {
	printf '%s\n' '---status---'
	git -C "$MULTI/.build/2026.12.0" status --porcelain=v1
	printf '%s\n' '---index---'
	git -C "$MULTI/.build/2026.12.0" show :proxy/proxy.go
	printf '%s\n' '---worktree---'
	cat "$MULTI/.build/2026.12.0/proxy/proxy.go"
}
multi_before="$(multi_state)"
if multi_run && grep -q 'assembled snapshot OK' "$TMP/multi.out"; then
	ok "snapshot chain: dependent two-patch chain passes"
else
	bad "snapshot chain: dependent two-patch chain rejected: $(cat "$TMP/multi.out" "$TMP/multi.err")"
fi
if [ "$(multi_state)" = "$multi_before" ]; then
	ok "snapshot chain: verification leaves real fixture unchanged"
else
	bad "snapshot chain: verification modified the real fixture"
fi
if EXPECTED_UPSTREAM_COMMIT="$MULTI_SHA" sh "$MULTI/scripts/check-assembled-snapshot.sh" >"$TMP/noarg.out" 2>"$TMP/noarg.err"; then
	bad "snapshot: missing tag argument accepted"
elif ! grep -q 'missing upstream tag argument' "$TMP/noarg.err"; then
	bad "snapshot: missing tag argument rejection reason wrong"
else
	ok "snapshot: missing tag argument rejected"
fi
git -C "$MULTI/.build/2026.12.0" reset -q --hard HEAD
git -C "$MULTI/.build/2026.12.0" apply --index "$MULTI/patches/0001-first.patch"
missing_before="$(multi_state)"
if multi_run; then
	bad "snapshot chain: missing second patch accepted"
elif [ "$(multi_state)" != "$missing_before" ]; then
	bad "snapshot chain: failed verification modified the real fixture"
elif ! grep -q 'reverse apply failed at 0002-second.patch' "$TMP/multi.err" || ! grep -q '^  ' "$TMP/multi.err"; then
	bad "snapshot chain: failure diagnostics incomplete: $(cat "$TMP/multi.err")"
else
	ok "snapshot chain: missing second patch rejected without mutation"
fi
git -C "$MULTI/.build/2026.12.0" apply --index "$MULTI/patches/0002-second.patch"
printf '0002-second.patch\n0001-first.patch\n' > "$MULTI/patches/series"
if multi_run; then
	bad "snapshot chain: reversed series order accepted"
else
	ok "snapshot chain: reversed series order rejected"
fi
# --- check-assembled-snapshot.sh: second patch alone (partial set) is rejected ---
ONLY2="$TMP/snapshot-only2"
mkdir -p "$ONLY2/scripts" "$ONLY2/patches" "$ONLY2/cache" "$ONLY2/.build/2026.12.0/proxy"
cp "$ROOT/scripts/check-assembled-snapshot.sh" "$ONLY2/scripts/"
printf 'package cache\n' > "$ONLY2/cache/engine.go"
printf 'l1\nl2\nl3\nl4\nl5\n' > "$ONLY2/.build/2026.12.0/proxy/proxy.go"
git init -q "$ONLY2/.build/2026.12.0"
git -C "$ONLY2/.build/2026.12.0" config user.email t@example.com
git -C "$ONLY2/.build/2026.12.0" config user.name t
git -C "$ONLY2/.build/2026.12.0" add proxy/proxy.go
git -C "$ONLY2/.build/2026.12.0" commit -qm upstream
ONLY2_SHA="$(git -C "$ONLY2/.build/2026.12.0" rev-parse HEAD)"
cat > "$ONLY2/patches/0001-first.patch" <<'ONLY2_FIRST'
diff --git a/proxy/proxy.go b/proxy/proxy.go
--- a/proxy/proxy.go
+++ b/proxy/proxy.go
@@ -1,4 +1,4 @@
-l1
+A1
 l2
 l3
 l4
ONLY2_FIRST
cat > "$ONLY2/patches/0002-second.patch" <<'ONLY2_SECOND'
diff --git a/proxy/proxy.go b/proxy/proxy.go
--- a/proxy/proxy.go
+++ b/proxy/proxy.go
@@ -2,4 +2,4 @@
 l2
 l3
 l4
-l5
+B5
ONLY2_SECOND
printf '0001-first.patch\n0002-second.patch\n' > "$ONLY2/patches/series"
git -C "$ONLY2/.build/2026.12.0" apply --index "$ONLY2/patches/0002-second.patch"
cp -a "$ONLY2/cache" "$ONLY2/.build/2026.12.0/cache"
if EXPECTED_UPSTREAM_COMMIT="$ONLY2_SHA" sh "$ONLY2/scripts/check-assembled-snapshot.sh" 2026.12.0 >"$TMP/only2.out" 2>"$TMP/only2.err"; then
	bad "snapshot chain: only second patch accepted"
else
	ok "snapshot chain: only second patch rejected"
fi
# --- check-assembled-snapshot.sh: shallow linked worktree branch ---
WTSRC="$TMP/wt-src"
mkdir -p "$WTSRC/proxy"
printf 'a\n' > "$WTSRC/proxy/proxy.go"
git init -q "$WTSRC"
git -C "$WTSRC" config user.email t@example.com
git -C "$WTSRC" config user.name t
git -C "$WTSRC" add proxy/proxy.go
git -C "$WTSRC" commit -qm upstream
WT_SHA="$(git -C "$WTSRC" rev-parse HEAD)"
WT_MAIN="$TMP/wt-main"
git clone -q --depth 1 "file://$WTSRC" "$WT_MAIN"
git -C "$WT_MAIN" config user.email t@example.com
git -C "$WT_MAIN" config user.name t
WTR="$TMP/snapshot-worktree"
mkdir -p "$WTR/scripts" "$WTR/patches" "$WTR/cache" "$WTR/.build"
cp "$ROOT/scripts/check-assembled-snapshot.sh" "$WTR/scripts/"
printf 'package cache\n' > "$WTR/cache/engine.go"
WT_DIR="$WTR/.build/2026.12.0"
git -C "$WT_MAIN" worktree add --detach "$WT_DIR" HEAD >/dev/null 2>&1
cat > "$WTR/patches/0001-proxy.patch" <<'WT_PATCH'
diff --git a/proxy/proxy.go b/proxy/proxy.go
--- a/proxy/proxy.go
+++ b/proxy/proxy.go
@@ -1 +1 @@
-a
+b
WT_PATCH
printf '0001-proxy.patch\n' > "$WTR/patches/series"
git -C "$WT_DIR" apply --index "$WTR/patches/0001-proxy.patch"
cp -a "$WTR/cache" "$WT_DIR/cache"
wt_state() {
	printf '%s\n' '---head---'
	git -C "$WT_DIR" rev-parse HEAD
	printf '%s\n' '---gitfile---'
	cat "$WT_DIR/.git"
	printf '%s\n' '---status---'
	git -C "$WT_DIR" status --porcelain=v1
	printf '%s\n' '---index---'
	git -C "$WT_DIR" show :proxy/proxy.go
	printf '%s\n' '---worktree---'
	cat "$WT_DIR/proxy/proxy.go"
	printf '%s\n' '---main-state---'
	git -C "$WT_MAIN" status --porcelain=v1
	git -C "$WT_MAIN" worktree list --porcelain
}
wt_run() {
	EXPECTED_UPSTREAM_COMMIT="$WT_SHA" sh "$WTR/scripts/check-assembled-snapshot.sh" 2026.12.0 >"$TMP/wt.out" 2>"$TMP/wt.err"
}
if [ -f "$WT_DIR/.git" ] && [ "$(git -C "$WT_MAIN" rev-parse --is-shallow-repository)" = "true" ]; then
	wt_before="$(wt_state)"
	if wt_run && grep -q 'assembled snapshot OK' "$TMP/wt.out" && [ "$(wt_state)" = "$wt_before" ]; then
		ok "snapshot worktree: shallow linked worktree passes and stays unchanged"
	else
		bad "snapshot worktree: linked worktree check failed or mutated original: $(cat "$TMP/wt.out" "$TMP/wt.err")"
	fi
else
	bad "snapshot worktree: fixture is not a shallow linked worktree"
fi
git -C "$WT_DIR" config core.sparseCheckout true
if wt_run; then
	bad "snapshot worktree: sparse index/checkout accepted"
elif ! grep -q 'sparse index' "$TMP/wt.err"; then
	bad "snapshot worktree: sparse rejection reason wrong: $(cat "$TMP/wt.err")"
else
	ok "snapshot worktree: sparse index/checkout rejected"
fi
git -C "$WT_DIR" config --unset core.sparseCheckout
git -C "$WT_DIR" update-index --split-index
if wt_run; then
	bad "snapshot worktree: split index accepted"
elif ! grep -q 'split index' "$TMP/wt.err"; then
	bad "snapshot worktree: split index rejection reason wrong: $(cat "$TMP/wt.err")"
else
	ok "snapshot worktree: split index rejected"
fi
if [ "$fail" -ne 0 ]; then
	echo "CI build-flow tests: FAILED" >&2
	exit 1
fi
echo "CI build-flow tests: OK"
