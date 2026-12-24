#!/bin/sh
# Offline tests for latest-channel rollback protection and publication mutexes:
# - published Release recovery verifies latest read-only (never rolls back)
# - new/draft releases update latest with a guarded candidate version
# - publish-latest re-checks the channel before login/push
# - release and publish-latest share the ghcr-latest-push mutex
set -eu

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"
TMP="$(mktemp -d "${TMPDIR:-/tmp}/cfc-latest-guard.XXXXXX")"
cleanup() { rm -rf "$TMP"; }
trap cleanup EXIT INT TERM
fail=0
ok() { printf 'ok - %s\n' "$1"; }
bad() { printf 'not ok - %s\n' "$1" >&2; fail=1; }
PW="$ROOT/.github/workflows/pipeline.yml"
job_block() {
	awk -v job="$1" '
		$0 ~ "^  " job ":$" { p=1; next }
		p && /^  [^[:space:]]/ { exit }
		p { print }
	' "$2"
}
extract_job_step_full() {
	awk -v job="$1" -v want="$2" '
		$0 ~ "^  " job ":$" { injob=1; next }
		injob && /^  [^[:space:]]/ { exit }
		injob && /^      - name: / {
			if (cap) exit
			name=$0
			sub(/^      - name: /, "", name)
			on=(name==want)
			if (on) cap=1
			next
		}
		injob && cap { print }
	' "$3"
}
extract_job_run() {
	extract_job_step_full "$1" "$2" "$3" | awk '
		$0 == "        run: |" { r=1; next }
		r && /^          / { sub(/^          /, "", $0); print; next }
		r && /^[[:space:]]*$/ { print; next }
	'
}

# --- Static workflow contracts ---
release_block="$(job_block release "$PW")"
latest_block="$(job_block publish-latest "$PW")"
prom_latest="$(extract_job_run release "Update latest OCI tag" "$PW")"
if printf '%s\n' "$prom_latest" | grep -Fq 'INITIAL_RELEASE_STATE:-absent' &&
	printf '%s\n' "$prom_latest" | grep -Fq 'verify-published-latest' &&
	printf '%s\n' "$prom_latest" | grep -Fq -- '-candidate-version "$PROJECT_VERSION"' &&
	printf '%s\n' "$prom_latest" | grep -Fq 'update-latest'; then
	ok "promote release: published recovery verifies latest without writing; new release uses guarded update"
else
	bad "promote release: latest recovery/write branch contract incomplete"
fi
release_conc="$(printf '%s\n' "$release_block" | awk '/^    concurrency:/{p=1;next} p && /^    [^[:space:]]/{exit} p && /group: ghcr-latest-push/{found=1} END{print found+0}')"
latest_conc="$(printf '%s\n' "$latest_block" | awk '/^    concurrency:/{p=1;next} p && /^    [^[:space:]]/{exit} p && /group: ghcr-latest-push/{found=1} END{print found+0}')"
if [ "$release_conc" = 1 ] && [ "$latest_conc" = 1 ]; then
	ok "promote release: release and publish-latest share the ghcr-latest-push mutex"
else
	bad "promote release: release/publish-latest concurrency mutex missing"
fi
if printf '%s\n' "$latest_block" | grep -Fq 'Re-check latest channel state before push' &&
	printf '%s\n' "$latest_block" | grep -Fq './scripts/ci/check-latest-channel.sh' &&
	[ "$(printf '%s\n' "$latest_block" | grep -Fc "steps.channel.outputs.ok == 'true'")" = 2 ] &&
	printf '%s\n' "$latest_block" | grep -Fq "steps.channel.outputs.ok != 'true'"; then
	ok "publish-latest: login, push and skip note are gated by a fresh latest-channel check"
else
	bad "publish-latest: latest-channel guard is incomplete"
fi

# --- Update latest step behavior for draft/new vs published recovery ---
CMD_DIR="$TMP/cmdtest"
mkdir -p "$CMD_DIR/runner"
cat > "$CMD_DIR/runner/candidaterecord" <<'CMD_REC'
#!/bin/sh
printf 'candidaterecord %s\n' "$*" >> "$FAKE_STATE/record.log"
exit 0
CMD_REC
chmod +x "$CMD_DIR/runner/candidaterecord"
extract_job_run release "Update latest OCI tag" "$PW" > "$CMD_DIR/latest.sh"
DIG="$(printf '%064s' '' | tr ' ' c)"
rm -f "$CMD_DIR/record.log"
if (cd "$CMD_DIR" && RUNNER_TEMP="$CMD_DIR/runner" FAKE_STATE="$CMD_DIR" \
	IMAGE_REF="ghcr.io/example/repo@sha256:$DIG" \
	LATEST_IMAGE_REF="ghcr.io/example/repo:latest" IMAGE_DIGEST="sha256:$DIG" \
	PROJECT_VERSION=0.1.0 INITIAL_RELEASE_STATE=draft \
	sh latest.sh) >/dev/null 2>"$CMD_DIR/err"; then
	if grep -q "update-latest -source ghcr.io/example/repo@sha256:$DIG -latest ghcr.io/example/repo:latest -digest sha256:$DIG -candidate-version 0.1.0" "$CMD_DIR/record.log"; then
		ok "latest step: new release updates latest with guarded candidate version"
	else
		bad "latest step: update-latest arguments mismatch: $(cat "$CMD_DIR/record.log" 2>/dev/null)"
	fi
else
	bad "latest step: update latest path failed: $(cat "$CMD_DIR/err")"
fi
rm -f "$CMD_DIR/record.log"
if (cd "$CMD_DIR" && RUNNER_TEMP="$CMD_DIR/runner" FAKE_STATE="$CMD_DIR" \
	IMAGE_REF="ghcr.io/example/repo@sha256:$DIG" \
	LATEST_IMAGE_REF="ghcr.io/example/repo:latest" IMAGE_DIGEST="sha256:$DIG" \
	PROJECT_VERSION=0.1.0 INITIAL_RELEASE_STATE=published \
	sh latest.sh) >/dev/null 2>"$CMD_DIR/err"; then
	if grep -q "verify-published-latest -source ghcr.io/example/repo@sha256:$DIG -latest ghcr.io/example/repo:latest -digest sha256:$DIG -candidate-version 0.1.0" "$CMD_DIR/record.log" &&
		! grep -q 'update-latest' "$CMD_DIR/record.log"; then
		ok "latest step: published recovery verifies latest read-only and never rolls it back"
	else
		bad "latest step: published recovery path arguments mismatch: $(cat "$CMD_DIR/record.log" 2>/dev/null)"
	fi
else
	bad "latest step: published recovery path failed: $(cat "$CMD_DIR/err")"
fi

# --- Latest channel pre-push re-check script behavior ---
CH_DIR="$TMP/channel"
mkdir -p "$CH_DIR/bin"
cat > "$CH_DIR/bin/docker" <<'FAKE_DOCKER'
#!/bin/sh
printf 'docker %s\n' "$*" >> "${FAKE_CH_STATE:?}/docker.log"
case "${FAKE_CH_MODE:-ok}" in
	ok) cat "${FAKE_CH_RAW_FILE:?}"; exit 0 ;;
	notfound) printf 'ERROR: %s: not found\n' "$*" >&2; exit 1 ;;
	*) printf 'ERROR: registry unavailable\n' >&2; exit 1 ;;
esac
FAKE_DOCKER
chmod +x "$CH_DIR/bin/docker"
printf '{"schemaVersion":2}' > "$CH_DIR/raw.json"
CH_DIGEST="sha256:$(sha256sum "$CH_DIR/raw.json" | awk '{print $1}')"
ch_run() {
	: > "$CH_DIR/docker.log"
	: > "$CH_DIR/out"
	: > "$CH_DIR/err"
	(cd "$CH_DIR" && PATH="$CH_DIR/bin:/usr/bin:/bin" HOME="${HOME:-/tmp}" TMPDIR="$TMP" \
		GITHUB_OUTPUT="$CH_DIR/out" FAKE_CH_STATE="$CH_DIR" \
		FAKE_CH_RAW_FILE="$CH_DIR/raw.json" \
		IMAGE_NAME="ghcr.io/example/repo" \
		EXPECTED_LATEST_MANIFEST_DIGEST="${CH_EXPECTED:-}" \
		FAKE_CH_MODE="${CH_MODE:-ok}" \
		sh "$ROOT/scripts/ci/check-latest-channel.sh") >"$CH_DIR/stdout" 2>"$CH_DIR/stderr" || true
	awk -F= '$1=="ok"{print $2; exit}' "$CH_DIR/out"
}
CH_EXPECTED="$CH_DIGEST" CH_MODE=ok
if [ "$(ch_run)" = "true" ]; then
	ok "latest channel check: unchanged channel digest allows push"
else
	bad "latest channel check: unchanged channel digest rejected"
fi
CH_EXPECTED="sha256:$(printf '%064d' 0)" CH_MODE=ok
if [ "$(ch_run)" = "false" ] && grep -q 'docker buildx imagetools inspect --raw ghcr.io/example/repo:latest' "$CH_DIR/docker.log"; then
	ok "latest channel check: changed channel digest blocks older push"
else
	bad "latest channel check: changed channel digest was not blocked"
fi
CH_EXPECTED="" CH_MODE=notfound
if [ "$(ch_run)" = "true" ]; then
	ok "latest channel check: absent channel with no baseline allows first push"
else
	bad "latest channel check: absent channel rejected"
fi
CH_EXPECTED="" CH_MODE=ok
if [ "$(ch_run)" = "false" ]; then
	ok "latest channel check: unexpected existing channel blocks push"
else
	bad "latest channel check: unexpected existing channel allowed"
fi
CH_EXPECTED="$CH_DIGEST" CH_MODE=error
if [ "$(ch_run)" = "false" ]; then
	ok "latest channel check: unreadable channel with baseline fails closed"
else
	bad "latest channel check: unreadable channel with baseline allowed"
fi
CH_EXPECTED="md5:deadbeef" CH_MODE=ok
if [ "$(ch_run)" = "false" ]; then
	ok "latest channel check: invalid expected digest fails closed"
else
	bad "latest channel check: invalid expected digest allowed"
fi

if [ "$fail" -ne 0 ]; then
	echo "CI release latest guard tests: FAILED" >&2
	exit 1
fi
echo "CI release latest guard tests: OK"
