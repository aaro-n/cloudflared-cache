#!/bin/sh
# Offline tests for the read-only scheduled upstream checker:
# - project formal Release precondition and API failure handling
# - OCI metadata fake-Registry behavior (Go tests invoked below)
# - upstream tag+SHA comparison and fail-closed states
# - AI gate placeholder/parser behavior (real AI is NOT RUN)
# - side-effect isolation (no build/push/Candidate/Promote/Release/tag writes)
# - upstream-check.yml trigger/permission/command contract
set -eu

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"
TMP="$(mktemp -d "${TMPDIR:-/tmp}/cfc-upstream-watch.XXXXXX")"
cleanup() { rm -rf "$TMP"; }
trap cleanup EXIT INT TERM

fail=0
ok() { printf 'ok - %s\n' "$1"; }
bad() { printf 'not ok - %s\n' "$1" >&2; fail=1; }

UW="$ROOT/.github/workflows/pipeline.yml"
TW="$UW"
CW="$UW"
PW="$UW"
LW="$ROOT/.github/workflows/release-image.yml"
VERIFY="$ROOT/scripts/verify.sh"
WATCH="$ROOT/scripts/upstream-watch.sh"

# --- Phase F2 (Go unit tests): fake Registry records all request paths and
# asserts that no layer blob (only manifest/index + config) is requested.
if (cd "$ROOT/scripts/candidaterecord" && go test -count=1 -run '^TestUpstreamOCIMetadata' . >"$TMP/go-oci.out" 2>&1); then
	ok "OCI metadata: fake Registry tests passed (no layer blob requests)"
else
	bad "OCI metadata: fake Registry tests failed: $(tail -20 "$TMP/go-oci.out")"
fi

# --- Fake command environment -------------------------------------------------
BIN="$TMP/bin"
LOG_DIR="$TMP/logs"
mkdir -p "$BIN" "$LOG_DIR"
PROJECT_RELEASES="$TMP/project-releases.tsv"
UPSTREAM_RELEASES="$TMP/upstream-releases.tsv"
SUMMARY="$TMP/summary.md"
OUTPUT="$TMP/github-output"
WATCH_ERR="$LOG_DIR/watch.err"
: > "$PROJECT_RELEASES"
: > "$UPSTREAM_RELEASES"
: > "$SUMMARY"
: > "$OUTPUT"

cat > "$BIN/gh" <<'FAKE_GH'
#!/bin/sh
set -eu
printf 'gh %s\n' "$*" >> "${FAKE_GH_LOG:?}"
[ "${1:-}" = "api" ] || { echo "fake gh: unsupported command" >&2; exit 1; }
case " $* " in
	*"repos/${FAKE_UPSTREAM_GH_REPO}/compare/"*)
		[ "${FAKE_COMPARE_GH_RC:-0}" = 0 ] || { echo "fake gh: compare API failure" >&2; exit "${FAKE_COMPARE_GH_RC}"; }
		if [ -n "${FAKE_UPSTREAM_COMPARE_FILE:-}" ]; then
			cat "$FAKE_UPSTREAM_COMPARE_FILE"
		else
			printf '%s\n' '{"status":"ahead","ahead_by":1,"total_commits":1,"commits":[{"sha":"aaaaaaaaaaaa","commit":{"message":"TUN-test: sample upstream change"}}],"files":[{"filename":"cmd/cloudflared/tunnel/cmd.go","status":"modified","additions":1,"deletions":1,"patch":"@@ sample @@"}],"file_count":1}'
		fi
		exit 0
		;;
esac
case " $* " in
	*" --paginate "*) ;;
	*) echo "fake gh: missing --paginate" >&2; exit 1 ;;
esac
case " $* " in
	*"repos/${FAKE_PROJECT_REPO}/releases?per_page=100"*)
		[ "${FAKE_PROJECT_GH_RC:-0}" = 0 ] || { echo "fake gh: project API failure" >&2; exit "${FAKE_PROJECT_GH_RC}"; }
		cat "${FAKE_PROJECT_RELEASES_FILE:?}"
		;;
	*"repos/${FAKE_UPSTREAM_GH_REPO}/releases?per_page=100"*)
		[ "${FAKE_UPSTREAM_GH_RC:-0}" = 0 ] || { echo "fake gh: upstream API failure" >&2; exit "${FAKE_UPSTREAM_GH_RC}"; }
		cat "${FAKE_UPSTREAM_RELEASES_FILE:?}"
		;;
	*)
		echo "fake gh: unexpected endpoint: $*" >&2
		exit 1
		;;
esac
FAKE_GH

REAL_GIT="$(command -v git)"
cat > "$BIN/git" <<FAKE_GIT
#!/bin/sh
printf 'git %s\\n' "\$*" >> "\${FAKE_GIT_LOG:?}"
exec "$REAL_GIT" "\$@"
FAKE_GIT

cat > "$BIN/docker" <<'FAKE_DOCKER'
#!/bin/sh
printf 'docker %s\n' "$*" >> "${FAKE_LOG_DIR:?}/docker.log"
echo "fake docker: read-only watcher must not call docker" >&2
exit 99
FAKE_DOCKER

cat > "$BIN/curl" <<'FAKE_CURL'
#!/bin/sh
set -eu
printf 'curl' >> "${FAKE_CF_LOG:?}"
for a in "$@"; do printf ' %s' "$a" >> "${FAKE_CF_LOG:?}"; done
printf '\n' >> "${FAKE_CF_LOG:?}"
data=""; out=""; writeout=""; header_file=""
while [ "$#" -gt 0 ]; do
	case "$1" in
		--output) out="$2"; shift 2 ;;
		--write-out) writeout="$2"; shift 2 ;;
		--data-binary) case "$2" in @*) data="${2#@}" ;; *) data="" ;; esac; shift 2 ;;
		--header) case "$2" in @*) header_file="${2#@}" ;; esac; shift 2 ;;
		--max-time | --request) shift 2 ;;
		--silent | --show-error) shift ;;
		*) shift ;;
	esac
done
	if [ -n "${FAKE_CF_CAPTURE_DIR:-}" ]; then
		mkdir -p "$FAKE_CF_CAPTURE_DIR"
		[ -z "$data" ] || cp "$data" "$FAKE_CF_CAPTURE_DIR/request.json"
		if [ -n "$header_file" ] && [ -f "$header_file" ] && grep -Eq '^Authorization: Bearer [^[:space:]]+$' "$header_file"; then
			printf 'present\n' > "$FAKE_CF_CAPTURE_DIR/auth-header-present"
		fi
		if [ -n "$header_file" ] && [ -f "$header_file" ] && grep -Eq '^cf-aig-gateway-id: [^[:space:]]+$' "$header_file"; then
			printf 'present\n' > "$FAKE_CF_CAPTURE_DIR/gateway-header-present"
		fi
	fi
if [ "${FAKE_CF_CURL_RC:-0}" != 0 ]; then exit "$FAKE_CF_CURL_RC"; fi
[ -z "$out" ] || cp "${FAKE_CF_RESPONSE_FILE:?}" "$out"
[ -z "$writeout" ] || printf '%s' "${FAKE_CF_HTTP_CODE:-200}"
exit 0
FAKE_CURL

cat > "$BIN/candidaterecord" <<'FAKE_INSPECTOR'
#!/bin/sh
set -eu
printf 'inspector %s\n' "$*" >> "${FAKE_LOG_DIR:?}/inspector.log"
if [ "${FAKE_OCI_RC:-0}" != 0 ]; then
	echo "${FAKE_OCI_ERR:-fake inspector failure}" >&2
	exit "${FAKE_OCI_RC}"
fi
if [ -n "${FAKE_OCI_RAW:-}" ]; then
	printf '%s\n' "$FAKE_OCI_RAW"
	exit 0
fi
ref=""; prev=""
for a in "$@"; do
	[ "$prev" = "-reference" ] && ref="$a"
	prev="$a"
done
[ -n "$ref" ] || { echo "fake inspector: missing -reference" >&2; exit 2; }
manifest_hex="${FAKE_OCI_MANIFEST_HEX:-$(printf '%064s' '' | tr ' ' 1)}"
config_hex="${FAKE_OCI_CONFIG_HEX:-$(printf '%064s' '' | tr ' ' 2)}"
printf '{"reference":"%s","manifest_digest":"sha256:%s","platform":"linux/amd64","config_digest":"sha256:%s","upstream_tag":"%s","upstream_revision":"%s"}\n' \
	"$ref" "$manifest_hex" "$config_hex" "${FAKE_OCI_TAG:?}" "${FAKE_OCI_SHA:?}"
FAKE_INSPECTOR
chmod +x "$BIN/gh" "$BIN/git" "$BIN/docker" "$BIN/candidaterecord" "$BIN/curl"

UP_REPO="$TMP/upstream-repo"
git init -q "$UP_REPO"
git -C "$UP_REPO" config user.email t@example.com
git -C "$UP_REPO" config user.name t
printf 'upstream\n' > "$UP_REPO/f"
git -C "$UP_REPO" add f
git -C "$UP_REPO" commit -qm c1
git -C "$UP_REPO" tag 2026.12.2
UP_SHA="$(git -C "$UP_REPO" rev-parse '2026.12.2^{}')"
UPSTREAM_ROW='2026.12.2	false	false	2026-12-19T00:00:00Z'
FORMAL_ROW='false	false	2026-12-19T00:00:00Z'

reset_state() {
	rm -rf "$LOG_DIR"
	mkdir -p "$LOG_DIR"
	: > "$LOG_DIR/gh.log"
	: > "$LOG_DIR/git.log"
	: > "$LOG_DIR/docker.log"
	: > "$LOG_DIR/inspector.log"
	: > "$LOG_DIR/curl.log"
	: > "$PROJECT_RELEASES"
	: > "$UPSTREAM_RELEASES"
	: > "$SUMMARY"
	: > "$OUTPUT"
	printf '%s\n' "$FORMAL_ROW" > "$PROJECT_RELEASES"
	printf '%s\n' "$UPSTREAM_ROW" > "$UPSTREAM_RELEASES"
	FAKE_PROJECT_GH_RC=0
	FAKE_UPSTREAM_GH_RC=0
	FAKE_COMPARE_GH_RC=0
	FAKE_UPSTREAM_COMPARE_FILE=
	FAKE_OCI_RC=0
	FAKE_OCI_TAG=2026.12.2
	FAKE_OCI_SHA=$UP_SHA
	FAKE_OCI_RAW=
	export FAKE_PROJECT_GH_RC FAKE_UPSTREAM_GH_RC FAKE_COMPARE_GH_RC FAKE_UPSTREAM_COMPARE_FILE FAKE_OCI_RC FAKE_OCI_TAG FAKE_OCI_SHA FAKE_OCI_RAW
	W_CF_API_TOKEN=
	W_CF_ACCOUNT_ID=
	W_CF_AI_GATEWAY_ID=
	W_CF_AI_MODEL=
	W_CF_RESPONSE_FILE="$TMP/curl-response.json"
	W_CF_HTTP_CODE=200
	W_CF_CURL_RC=0
	: > "$W_CF_RESPONSE_FILE"
	W_CF_CAPTURE_DIR=""
}

watch_run() {
	( cd "$ROOT" && env \
		PATH="$BIN:$PATH" \
		EVENT_NAME="${W_EVENT:-schedule}" \
		GITHUB_REF="${W_REF:-refs/heads/main}" \
		GITHUB_REPOSITORY=example/repo \
		GITHUB_ACTOR=test-actor \
		GH_TOKEN=secret-gh-token-value \
		GHCR_READ_TOKEN=secret-ghcr-token-value \
		GHCR_USERNAME=test-actor \
		CANDIDATECORD_BIN="$BIN/candidaterecord" \
		FAKE_GH_LOG="$LOG_DIR/gh.log" \
		FAKE_GIT_LOG="$LOG_DIR/git.log" \
		FAKE_LOG_DIR="$LOG_DIR" \
		FAKE_PROJECT_REPO=example/repo \
		FAKE_UPSTREAM_GH_REPO=cloudflare/cloudflared \
		FAKE_PROJECT_RELEASES_FILE="$PROJECT_RELEASES" \
		FAKE_UPSTREAM_RELEASES_FILE="$UPSTREAM_RELEASES" \
		FAKE_PROJECT_GH_RC="${FAKE_PROJECT_GH_RC:-0}" \
		FAKE_UPSTREAM_GH_RC="${FAKE_UPSTREAM_GH_RC:-0}" \
		FAKE_COMPARE_GH_RC="${FAKE_COMPARE_GH_RC:-0}" \
		FAKE_UPSTREAM_COMPARE_FILE="${FAKE_UPSTREAM_COMPARE_FILE:-}" \
		FAKE_OCI_RC="${FAKE_OCI_RC:-0}" \
		FAKE_OCI_TAG="${FAKE_OCI_TAG:-2026.12.2}" \
		FAKE_OCI_SHA="${FAKE_OCI_SHA:-$UP_SHA}" \
		FAKE_OCI_RAW="${FAKE_OCI_RAW:-}" \
		FAKE_CF_LOG="$LOG_DIR/curl.log" \
		FAKE_CF_RESPONSE_FILE="$W_CF_RESPONSE_FILE" \
		FAKE_CF_HTTP_CODE="${W_CF_HTTP_CODE:-200}" \
		FAKE_CF_CURL_RC="${W_CF_CURL_RC:-0}" \
		FAKE_CF_CAPTURE_DIR="${W_CF_CAPTURE_DIR:-}" \
		CF_API_TOKEN="${W_CF_API_TOKEN:-}" \
		CF_ACCOUNT_ID="${W_CF_ACCOUNT_ID:-}" \
		CF_AI_GATEWAY_ID="${W_CF_AI_GATEWAY_ID:-}" \
		CF_AI_MODEL="${W_CF_AI_MODEL:-}" \
		UPSTREAM_REPO="$UP_REPO" \
		UPSTREAM_GITHUB_REPO=cloudflare/cloudflared \
		GITHUB_STEP_SUMMARY="$SUMMARY" \
		GITHUB_OUTPUT="$OUTPUT" \
		sh ./scripts/upstream-watch.sh )
}

status_of() {
	awk -F= '$1 == "status" { print $2; exit }' "$OUTPUT" 2>/dev/null || true
}

assert_watcher_readonly() {
	label="$1"
	if [ -s "$LOG_DIR/docker.log" ]; then
		bad "$label: docker was invoked: $(cat "$LOG_DIR/docker.log")"
	fi
	if [ -s "$LOG_DIR/gh.log" ] && grep -Eq 'release create|workflow run|workflow dispatch|--method|secret-gh' "$LOG_DIR/gh.log"; then
		bad "$label: gh write/dispatch command invoked"
	fi
	if [ -s "$LOG_DIR/git.log" ] && grep -vEq '^git ls-remote --tags ' "$LOG_DIR/git.log"; then
		bad "$label: non-read-only git command invoked: $(cat "$LOG_DIR/git.log")"
	fi
	if grep -Fq 'secret-ghcr-token-value' "$SUMMARY" "$OUTPUT" "$WATCH_ERR" 2>/dev/null ||
		grep -Fq 'secret-gh-token-value' "$SUMMARY" "$OUTPUT" "$WATCH_ERR" 2>/dev/null; then
		bad "$label: token leaked into watcher output"
	fi
}

# --- Project formal Release checker (standalone shell helper) -----------------
project_check() {
	( cd "$ROOT" && env \
		PATH="$BIN:$PATH" \
		GITHUB_REPOSITORY=example/repo \
		FAKE_GH_LOG="$LOG_DIR/gh.log" \
		FAKE_PROJECT_REPO=example/repo \
		FAKE_UPSTREAM_GH_REPO=cloudflare/cloudflared \
		FAKE_PROJECT_RELEASES_FILE="$PROJECT_RELEASES" \
		FAKE_UPSTREAM_RELEASES_FILE="$UPSTREAM_RELEASES" \
		FAKE_PROJECT_GH_RC="${FAKE_PROJECT_GH_RC:-0}" \
		sh ./scripts/check-project-release.sh )
}

# no release
reset_state
: > "$PROJECT_RELEASES"
if out="$(project_check 2>&1)" && [ "$out" = "status=no_project_release" ]; then
	ok "project release: empty API result -> no_project_release"
else
	bad "project release: empty API result failed: $out"
fi
if grep -Fq -- '--paginate' "$LOG_DIR/gh.log" && grep -Fq 'repos/example/repo/releases?per_page=100' "$LOG_DIR/gh.log"; then
	ok "project release: query is paginated and bound to current repository"
else
	bad "project release: query missing --paginate or current repository"
fi
# Candidate Pre-release / Draft only
for row in 'false	true	2026-12-19T00:00:00Z' 'true	false	'; do
	reset_state
	printf '%s\n' "$row" > "$PROJECT_RELEASES"
	if out="$(project_check 2>&1)" && [ "$out" = "status=no_project_release" ]; then
		ok "project release: draft/prerelease excluded ($row)"
	else
		bad "project release: draft/prerelease misclassified: $out"
	fi
done
# Mixed pages (formal release on second page/row)
reset_state
printf 'false\ttrue\t2026-12-18T00:00:00Z\ntrue\tfalse\t\n%s\n' "$FORMAL_ROW" > "$PROJECT_RELEASES"
if out="$(project_check 2>&1)" && [ "$out" = "status=project_release_exists" ]; then
	ok "project release: formal release found across paginated output"
else
	bad "project release: paginated mixed result failed: $out"
fi
# API failures fail closed
for code in 401 403 404 500 503 2; do
	reset_state
	FAKE_PROJECT_GH_RC=$code
	if out="$(project_check 2>&1)"; then
		bad "project release: API failure $code accepted"
	elif printf '%s\n' "$out" | grep -Fq 'status=error'; then
		ok "project release: API failure $code fails closed"
	else
		bad "project release: API failure $code not reported as error"
	fi
done
# Malformed rows fail closed
malformed_ok=1
for row in 'not-json' 'maybe	false	2026-12-19T00:00:00Z' 'false	maybe	2026-12-19T00:00:00Z' 'false	false	' 'false	false	not-a-timestamp' 'false	false	2026-12-19T00:00:00Z	extra'; do
	reset_state
	printf '%s\n' "$row" > "$PROJECT_RELEASES"
	if out="$(project_check 2>&1)"; then
		bad "project release: malformed row accepted: $row"
		malformed_ok=0
	elif ! printf '%s\n' "$out" | grep -Fq 'status=error'; then
		bad "project release: malformed row not reported as error: $row"
		malformed_ok=0
	fi
done
[ "$malformed_ok" = 1 ] && ok "project release: malformed status/timestamp/fields fail closed"

# --- Watcher runtime contract and state machine -------------------------------
# Manual dispatch must be main-only and fail before any API/Registry access.
reset_state
W_EVENT=workflow_dispatch W_REF=refs/heads/feature WATCH_ERR="$TMP/watch-manual.out"
if watch_run >"$TMP/watch-manual.out" 2>"$LOG_DIR/watch.err"; then
	bad "watcher ref guard: manual non-main dispatch accepted"
elif [ ! -s "$LOG_DIR/gh.log" ] && [ ! -s "$LOG_DIR/inspector.log" ] && [ ! -s "$LOG_DIR/git.log" ]; then
	ok "watcher ref guard: manual non-main dispatch fails before API/Registry access"
else
	bad "watcher ref guard: non-main dispatch reached external reads"
fi
W_EVENT= W_REF=
assert_watcher_readonly "watcher ref guard"

# No formal Release -> skip, no GHCR/inspector/upstream/AI.
reset_state
: > "$PROJECT_RELEASES"
if watch_run >"$TMP/watch-norel.out" 2>"$LOG_DIR/watch.err" &&
	[ "$(status_of)" = "no_project_release" ] &&
	grep -Fq 'no_project_release' "$SUMMARY" &&
	grep -Fq 'GHCR :latest was not accessed' "$SUMMARY" &&
	[ ! -s "$LOG_DIR/inspector.log" ] &&
	! grep -Fq 'cloudflare/cloudflared' "$LOG_DIR/gh.log" &&
	[ ! -s "$LOG_DIR/git.log" ]; then
	ok "watcher state: no formal Release -> no_project_release, zero GHCR/upstream/AI calls"
else
	bad "watcher state: no formal Release path incorrect: $(cat "$SUMMARY" 2>/dev/null)"
fi
assert_watcher_readonly "watcher no_project_release"

reset_state
printf 'false\ttrue\t2026-12-19T00:00:00Z\n' > "$PROJECT_RELEASES"
if watch_run >/dev/null 2>"$LOG_DIR/watch.err" && [ "$(status_of)" = "no_project_release" ] && [ ! -s "$LOG_DIR/inspector.log" ]; then
	ok "watcher state: Candidate Pre-release is not treated as a formal project Release"
else
	bad "watcher state: Candidate Pre-release treated as formal Release"
fi

reset_state
printf 'true\tfalse\t\n' > "$PROJECT_RELEASES"
if watch_run >/dev/null 2>"$LOG_DIR/watch.err" && [ "$(status_of)" = "no_project_release" ] && [ ! -s "$LOG_DIR/inspector.log" ]; then
	ok "watcher state: Draft Release is not treated as a formal project Release"
else
	bad "watcher state: Draft Release treated as formal Release"
fi

# Project API failure -> error, no GHCR.
reset_state
FAKE_PROJECT_GH_RC=500
if watch_run >/dev/null 2>"$LOG_DIR/watch.err"; then
	bad "watcher: project Release API failure accepted"
elif [ "$(status_of)" = "error" ] && [ ! -s "$LOG_DIR/inspector.log" ]; then
	ok "watcher: project Release API failure fails closed before GHCR"
else
	bad "watcher: project Release API failure state incorrect"
fi
FAKE_PROJECT_GH_RC=0

# Malformed project release row -> error.
reset_state
printf 'maybe\tfalse\t2026-12-19T00:00:00Z\n' > "$PROJECT_RELEASES"
if watch_run >/dev/null 2>"$LOG_DIR/watch.err"; then
	bad "watcher: malformed project Release response accepted"
elif [ "$(status_of)" = "error" ] && [ ! -s "$LOG_DIR/inspector.log" ]; then
	ok "watcher: malformed project Release response fails closed"
else
	bad "watcher: malformed project Release state incorrect"
fi

# OCI metadata failures fail closed.
oci_fail_ok=1
for mode in exit invalid missing-field; do
	reset_state
	case "$mode" in
		exit) FAKE_OCI_RC=1 ;;
		invalid) FAKE_OCI_RAW='not-json' ;;
		missing-field) FAKE_OCI_RAW='{"reference":"ghcr.io/example/repo:latest","manifest_digest":"sha256:1111111111111111111111111111111111111111111111111111111111111111","platform":"linux/amd64","config_digest":"sha256:2222222222222222222222222222222222222222222222222222222222222222","upstream_tag":"2026.12.2"}' ;;
	esac
	if watch_run >/dev/null 2>"$LOG_DIR/watch.err"; then
		bad "watcher: OCI metadata failure accepted ($mode)"
		oci_fail_ok=0
	elif [ "$(status_of)" != "error" ] || [ ! -s "$LOG_DIR/inspector.log" ]; then
		bad "watcher: OCI metadata failure state incorrect ($mode)"
		oci_fail_ok=0
	fi
done
[ "$oci_fail_ok" = 1 ] && ok "watcher: OCI metadata failures fail closed before upstream/AI"
FAKE_OCI_RC=0
FAKE_OCI_RAW=

# Unchanged comparison: both tag and SHA equal -> skip, no AI/build.
reset_state
if watch_run >"$TMP/watch-unchanged.out" 2>"$LOG_DIR/watch.err" &&
	[ "$(status_of)" = "skip_unchanged" ] &&
	grep -Fq 'skip_unchanged' "$SUMMARY" &&
	grep -Fq 'AI compatibility evaluation: NOT RUN — reserved only' "$SUMMARY" &&
	grep -Fq 'AI gate: NOT RUN (unchanged)' "$SUMMARY" &&
	grep -Fq -- '-reference ghcr.io/example/repo:latest' "$LOG_DIR/inspector.log" &&
	grep -Fq -- '-platform linux/amd64' "$LOG_DIR/inspector.log"; then
	ok "watcher state: tag+SHA unchanged -> skip_unchanged without AI/build"
else
	bad "watcher state: unchanged comparison failed: $(cat "$SUMMARY" 2>/dev/null)"
fi
assert_watcher_readonly "watcher skip_unchanged"

# Changed comparisons: either tag or SHA differing is changed and blocked at AI.
changed_ok=1
for spec in \
	"2026.12.1|$UP_SHA|tag-diff" \
	"2026.12.2|$(printf '%040s' '' | tr ' ' a)|sha-diff" \
	"2026.12.1|$(printf '%040s' '' | tr ' ' b)|both-diff"; do
	tag="${spec%%|*}"
	rest="${spec#*|}"
	sha="${rest%%|*}"
	label="${spec##*|}"
	reset_state
	FAKE_OCI_TAG="$tag"
	FAKE_OCI_SHA="$sha"
	if watch_run >"$TMP/watch-$label.out" 2>"$LOG_DIR/watch.err" &&
		[ "$(status_of)" = "changed_blocked_ai" ] &&
		grep -Fq 'changed_blocked_ai' "$SUMMARY" &&
		grep -Fq 'AI compatibility evaluation: NOT RUN — reserved only' "$SUMMARY" &&
		grep -Fq 'AI gate: UNCERTAIN (not configured)' "$SUMMARY" &&
		grep -Fq 'Automatic Candidate creation: NOT RUN' "$SUMMARY"; then
		: # ok
	else
		bad "watcher state: changed comparison failed ($label): $(cat "$SUMMARY" 2>/dev/null)"
		changed_ok=0
	fi
	assert_watcher_readonly "watcher changed $label"
done
[ "$changed_ok" = 1 ] && ok "watcher state: tag/SHA differences -> changed, AI UNCERTAIN blocks Candidate/build"
FAKE_OCI_TAG=2026.12.2
FAKE_OCI_SHA=$UP_SHA

# Watcher integration with configured fake Cloudflare Workers AI response.
for ai_state in PASS BLOCKER; do
	reset_state
	if [ "$ai_state" = PASS ]; then
		printf '%s\n' '{"success":true,"errors":[],"messages":[],"result":{"response":"{\"result\":\"PASS\",\"reason\":\"fake api pass\"}"}}' > "$W_CF_RESPONSE_FILE"
	else
		printf '%s\n' '{"success":true,"errors":[],"messages":[],"result":{"response":"{\"result\":\"BLOCKER\",\"reason\":\"fake api blocker\"}"}}' > "$W_CF_RESPONSE_FILE"
	fi
	FAKE_OCI_TAG=2026.12.1
	W_CF_API_TOKEN=secret-watch-cf-token
	W_CF_ACCOUNT_ID=acc123
	W_CF_AI_GATEWAY_ID=gw-test
	W_CF_AI_MODEL=@cf/meta/llama-3.3-70b-instruct-fp8-fast
	W_CF_CAPTURE_DIR="$TMP/capture-$ai_state"
	if [ "$ai_state" = PASS ]; then
		want_status=changed_ai_pass
		want_gate='AI gate: PASS (cloudflare-workers-ai/@cf/meta/llama-3.3-70b-instruct-fp8-fast)'
	else
		want_status=changed_blocked_ai
		want_gate='AI gate: BLOCKER (cloudflare-workers-ai/@cf/meta/llama-3.3-70b-instruct-fp8-fast)'
	fi
	if watch_run >"$TMP/watch-ai-$ai_state.out" 2>"$LOG_DIR/watch.err" &&
		[ "$(status_of)" = "$want_status" ] &&
		grep -Fq 'AI compatibility evaluation: completed' "$SUMMARY" &&
		grep -Fq "$want_gate" "$SUMMARY" &&
		grep -Fq 'Automatic Candidate creation: NOT RUN' "$SUMMARY" &&
		[ -s "$LOG_DIR/curl.log" ] &&
		[ -f "$W_CF_CAPTURE_DIR/gateway-header-present" ] &&
		jq -e '
			(.input.messages[1].content | contains("TUN-test: sample upstream change")) and
			(.input.messages[1].content | contains("Project patched upstream files"))
		' "$W_CF_CAPTURE_DIR/request.json" >/dev/null 2>&1 &&
		! grep -Fq 'secret-watch-cf-token' "$SUMMARY" "$OUTPUT" "$LOG_DIR/watch.err" "$LOG_DIR/curl.log"; then
		: # ok
	else
		bad "watcher AI gate integration failed ($ai_state): $(cat "$SUMMARY" 2>/dev/null)"
	fi
	assert_watcher_readonly "watcher AI $ai_state"
done
ok "watcher state: configured Cloudflare gate PASS/BLOCKER results mapped (PASS=changed_ai_pass, BLOCKER=blocked)"

reset_state
FAKE_OCI_TAG=2026.12.1
W_CF_API_TOKEN=secret-watch-cf-token
W_CF_ACCOUNT_ID=acc123
W_CF_AI_GATEWAY_ID=gw-test
W_CF_AI_MODEL=@cf/meta/llama-3.3-70b-instruct-fp8-fast
FAKE_COMPARE_GH_RC=1
if watch_run >/dev/null 2>"$LOG_DIR/watch.err"; then
	bad "watcher: upstream compare failure accepted"
elif [ "$(status_of)" != "error" ]; then
	bad "watcher: upstream compare failure status incorrect ($(status_of))"
else
	ok "watcher: upstream compare API failure fails closed"
fi
reset_state

# Upstream detection failures fail closed.
upstream_fail_ok=1
for case_name in api-fail no-stable unresolved-commit; do
	reset_state
	case "$case_name" in
		api-fail) FAKE_UPSTREAM_GH_RC=503 ;;
		no-stable) : > "$UPSTREAM_RELEASES" ;;
		unresolved-commit) printf '2026.99.0\tfalse\tfalse\t2026-12-19T00:00:00Z\n' > "$UPSTREAM_RELEASES" ;;
	esac
	if watch_run >/dev/null 2>"$LOG_DIR/watch.err"; then
		bad "watcher: upstream failure accepted ($case_name)"
		upstream_fail_ok=0
	elif [ "$(status_of)" != "error" ]; then
		bad "watcher: upstream failure status incorrect ($case_name)"
		upstream_fail_ok=0
	fi
done
[ "$upstream_fail_ok" = 1 ] && ok "watcher: upstream API/no-stable/unresolved-commit fail closed"
FAKE_UPSTREAM_GH_RC=0

# --- AI gate missing config and strict parser -------------------------------
GATE="$ROOT/scripts/ai-compatibility-gate.sh"
VALIDATE="$ROOT/scripts/ai-gate-validate.sh"
gate_out="$(env -u CF_API_TOKEN -u CF_ACCOUNT_ID -u CF_AI_GATEWAY_ID -u CF_AI_MODEL sh "$GATE" --latest-tag 2026.12.0 --latest-sha 735442ba3f83806cb7e9c350d94b1b3904de1638 --upstream-tag 2026.12.2 --upstream-sha 73fc76dfd2d2af8e9714d0b31fbb81b95e4f40df)"
printf '%s\n' "$gate_out" > "$TMP/gate-placeholder.json"
if [ "$(sh "$VALIDATE" "$TMP/gate-placeholder.json")" = "UNCERTAIN" ] &&
	jq -e '.result == "UNCERTAIN" and .evaluator == "not-configured" and (.inputs_digest | test("^sha256:[0-9a-f]{64}$"))' "$TMP/gate-placeholder.json" >/dev/null 2>&1; then
	ok "AI gate: missing configuration -> UNCERTAIN/not-configured, never PASS"
else
	bad "AI gate missing-config output invalid: $gate_out"
fi

make_gate_json() {
	printf '%s\n' "$2" > "$TMP/$1.json"
}
make_gate_json pass '{"result":"PASS","reason":"test-only fake pass","inputs_digest":"sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef","evaluator":"test-only"}'
make_gate_json blocker '{"result":"BLOCKER","reason":"test-only blocker","inputs_digest":"sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef","evaluator":"test-only"}'
make_gate_json uncertain '{"result":"UNCERTAIN","reason":"test-only uncertain","inputs_digest":"sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef","evaluator":"test-only"}'
parser_ok=1
for pair in 'pass|PASS' 'blocker|BLOCKER' 'uncertain|UNCERTAIN'; do
	name="${pair%%|*}"
	want="${pair#*|}"
	if [ "$(sh "$VALIDATE" "$TMP/$name.json")" != "$want" ]; then
		bad "AI gate parser: expected $want for $name"
		parser_ok=0
	fi
done
[ "$parser_ok" = 1 ] && ok "AI gate parser: PASS/BLOCKER/UNCERTAIN test-only outputs recognized"
make_gate_json fail '{"result":"FAIL","reason":"legacy fail rejected","inputs_digest":"sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef","evaluator":"test-only"}'
if sh "$VALIDATE" "$TMP/fail.json" >/dev/null 2>&1; then
	bad "AI gate parser: legacy FAIL accepted"
else
	ok "AI gate parser: legacy FAIL rejected"
fi

invalid_ok=1
i=0
for raw in \
	'' \
	'not-json' \
	'{"result":"MAYBE","reason":"x","inputs_digest":"sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef","evaluator":"test-only"}' \
	'{"result":"PASS","reason":"x","inputs_digest":"bad","evaluator":"test-only"}' \
	'{"result":"PASS","reason":"","inputs_digest":"sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef","evaluator":"test-only"}' \
	'{"result":"PASS","reason":"x","inputs_digest":"sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef","evaluator":"test-only","extra":1}' \
	'{"result":"PASS","reason":"x","inputs_digest":"sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"}'; do
	i=$((i + 1))
	make_gate_json "invalid-$i" "$raw"
	if sh "$VALIDATE" "$TMP/invalid-$i.json" >/dev/null 2>&1; then
		bad "AI gate parser: invalid output accepted (#$i)"
		invalid_ok=0
	fi
done
[ "$invalid_ok" = 1 ] && ok "AI gate parser: empty/malformed/schema/result/digest errors rejected"

# Library runner maps missing/failing/timeout/invalid evaluator to UNCERTAIN.
mkdir -p "$TMP/fake-gates"
make_gate() {
	name="$1"; body="$2"
	printf '#!/bin/sh\n%s\n' "$body" > "$TMP/fake-gates/$name.sh"
	chmod +x "$TMP/fake-gates/$name.sh"
}
make_gate pass 'printf '\''{"result":"PASS","reason":"fake pass","inputs_digest":"sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef","evaluator":"test-only"}\n'\'''
make_gate blocker 'printf '\''{"result":"BLOCKER","reason":"fake blocker","inputs_digest":"sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef","evaluator":"test-only"}\n'\'''
make_gate uncertain 'printf '\''{"result":"UNCERTAIN","reason":"fake uncertain","inputs_digest":"sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef","evaluator":"test-only"}\n'\'''
make_gate fail 'exit 3'
make_gate empty 'exit 0'
make_gate malformed 'printf "not-json\n"'
make_gate invalid-result 'printf '\''{"result":"MAYBE","reason":"x","inputs_digest":"sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef","evaluator":"test-only"}\n'\'''
make_gate sleepy 'sleep 3; printf '\''{"result":"PASS","reason":"late","inputs_digest":"sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef","evaluator":"test-only"}\n'\'''
run_lib_gate() {
	(
		ROOT="$ROOT"
		export ROOT
		. "$ROOT/scripts/ai-gate-lib.sh"
		AI_GATE_TIMEOUT_SECONDS="${AI_GATE_TIMEOUT_SECONDS:-5}"
		export AI_GATE_TIMEOUT_SECONDS
		run_ai_gate "$1"
		printf '%s\n' "$AI_GATE_RESULT"
	)
}
lib_ok=1
for spec in \
	"$TMP/fake-gates/pass.sh|PASS" \
	"$TMP/fake-gates/blocker.sh|BLOCKER" \
	"$TMP/fake-gates/uncertain.sh|UNCERTAIN" \
	"$TMP/fake-gates/fail.sh|UNCERTAIN" \
	"$TMP/fake-gates/empty.sh|UNCERTAIN" \
	"$TMP/fake-gates/malformed.sh|UNCERTAIN" \
	"$TMP/fake-gates/invalid-result.sh|UNCERTAIN"; do
	gate_path="${spec%%|*}"
	want="${spec#*|}"
	got="$(run_lib_gate "$gate_path")"
	if [ "$got" != "$want" ]; then
		bad "AI gate lib: want $want for ${gate_path##*/}, got $got"
		lib_ok=0
	fi
done
timed_out="$(AI_GATE_TIMEOUT_SECONDS=1 run_lib_gate "$TMP/fake-gates/sleepy.sh")"
if [ "$timed_out" != "UNCERTAIN" ]; then
	bad "AI gate lib: timeout not mapped to UNCERTAIN (got $timed_out)"
	lib_ok=0
fi
[ "$lib_ok" = 1 ] && ok "AI gate lib: missing/fail/timeout/empty/invalid output maps to UNCERTAIN"

# Production gate uses the fixed Cloudflare endpoint and env token; watcher has no evaluator command override.
if grep -Fq 'https://api.cloudflare.com/client/v4/accounts/' "$GATE" &&
	grep -Fq 'CF_API_TOKEN' "$GATE" &&
	grep -Fq -- '--header "@$header_file"' "$GATE" &&
	! grep -Eq 'AI_GATE_SCRIPT|EVALUATOR_CMD|evaluator_cmd' "$WATCH" &&
	! grep -Fq 'CF_API_TOKEN' "$WATCH"; then
	ok "AI gate: fixed Cloudflare endpoint via env token/header file; watcher has no evaluator command override"
else
	bad "AI gate: production gate or watcher includes unexpected hook"
fi

# --- Static workflow contract checks -----------------------------------------
uw_events="$(awk '/^on:/{p=1;next} p && /^permissions:/{exit} p' "$UW" |
	awk '/^  [A-Za-z_][A-Za-z0-9_-]*:/{k=$0; sub(/^  /,"",k); sub(/:.*/,"",k); print k}' |
	sort | tr '\n' ',' | sed 's/,$//')"
if [ "$uw_events" = "pull_request,push,release,schedule,workflow_dispatch" ]; then
	ok "workflow contract: pipeline triggers push, pull_request, release, workflow_dispatch and schedule"
else
	bad "workflow contract: pipeline events=$uw_events"
fi
if grep -A3 '^  push:' "$UW" | grep -Fq -- '- main' &&
	grep -A3 '^  release:' "$UW" | grep -Fq -- '- published' &&
	! awk '/^on:/{p=1;next} p && /^permissions:/{exit} p' "$UW" | grep -Eq '^  (pull_request_target|repository_dispatch):'; then
	ok "workflow contract: push is main-only, release is published-only and no forbidden trigger is present"
else
	bad "workflow contract: push branch or forbidden trigger invalid"
fi
uw_perms="$(awk '/^permissions:/{p=1;next} p && /^[^[:space:]]/{exit} p && NF {gsub(/^[[:space:]]+/,""); print}' "$UW" | sort | tr '\n' ';')"
if [ "$uw_perms" = "contents: read;" ] &&
	grep -A5 '^  precheck:' "$UW" | grep -Fq 'packages: read'; then
	ok "workflow contract: pipeline top-level permissions are read-only"
else
	bad "workflow contract: pipeline permissions not minimal read-only: $uw_perms"
fi
if ! grep -q '^  publish-latest:$' "$UW" &&
	! grep -Fq "publish_target == 'latest'" "$UW" &&
	grep -Fq "publish_target == 'upstream'" "$UW" &&
	grep -Fq "github.event_name == 'schedule'" "$UW" &&
	grep -Fq "publish_target == 'candidate'" "$UW" &&
	grep -Fq "github.event_name == 'release'" "$UW"; then
	ok "workflow contract: schedule publishes upstream tags after verify+AI; formal Release event enters Candidate flow"
else
	bad "workflow contract: schedule latest publication boundary invalid"
fi
if [ ! -f "$ROOT/.github/workflows/upstream-check.yml" ] &&
	grep -Fq './scripts/pipeline-precheck.sh' "$UW" &&
	grep -Fq './scripts/resolve-project-release.sh' "$ROOT/scripts/pipeline-precheck.sh" &&
	grep -Fq './scripts/detect-upstream.sh' "$ROOT/scripts/pipeline-precheck.sh"; then
	ok "workflow contract: unified schedule invokes precheck with formal Release resolution then upstream drift checks and upstream target"
else
	bad "workflow contract: unified schedule precheck or old workflow removal incomplete"
fi
if grep -Fq 'run_isolated sh ./scripts/test-ci-upstream-watch.sh' "$VERIFY"; then
	ok "verify gate: test-ci-upstream-watch.sh wired into scripts/verify.sh"
else
	bad "verify gate: test-ci-upstream-watch.sh not wired into scripts/verify.sh"
fi
if ! grep -Eq 'release-image|publish-release' "$UW" "$WATCH" "$ROOT/scripts/check-project-release.sh" &&
	[ ! -f "$LW" ] && grep -Fq 'workflow_dispatch' "$CW" && grep -Fq 'environment: release-promotion' "$PW"; then
	ok "workflow contract: legacy release-image removed; Candidate/Promote contracts untouched"
else
	bad "workflow contract: legacy removal or Candidate/Promote isolation check failed"
fi

# --- Full side-effect assertions for all watcher runs in this script ---------
if [ "$fail" -eq 0 ]; then
	ok "watcher side effects: no build/push/Candidate/Promote/Release/tag/latest writes observed"
fi

if [ "$fail" -ne 0 ]; then
	echo "CI upstream watch tests: FAILED" >&2
	exit 1
fi
echo "CI upstream watch tests: OK"
