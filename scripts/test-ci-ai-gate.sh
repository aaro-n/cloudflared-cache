#!/bin/sh
# Offline tests for the Cloudflare Workers AI compatibility gate.
# Fake curl supplies Cloudflare API responses; no network or real AI is used.
set -eu

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"
TMP="$(mktemp -d "${TMPDIR:-/tmp}/cfc-ai-gate-tests.XXXXXX")"
cleanup() { rm -rf "$TMP"; }
trap cleanup EXIT INT TERM

fail=0
ok() { printf 'ok - %s\n' "$1"; }
bad() { printf 'not ok - %s\n' "$1" >&2; fail=1; }
GATE="$ROOT/scripts/ai-compatibility-gate.sh"
VALIDATE="$ROOT/scripts/ai-gate-validate.sh"
SECRET="super-secret-cf-api-token-123"
ACCOUNT="023e105f4ecef8ad9ca31a8372d0c353"
GATEWAY="gw-test"
MODEL="@cf/meta/llama-3.3-70b-instruct-fp8-fast"
BIN="$TMP/bin"
LOG="$TMP/curl.log"
CAP="$TMP/capture"
RESP="$TMP/response.json"
OUT="$TMP/gate.json"
ERR="$TMP/gate.err"
mkdir -p "$BIN"

cat > "$BIN/curl" <<'FAKE_CURL'
#!/bin/sh
set -eu
printf 'curl' >> "${FAKE_CF_LOG:?}"
for a in "$@"; do printf ' %s' "$a" >> "${FAKE_CF_LOG:?}"; done
printf '\n' >> "${FAKE_CF_LOG:?}"
data=""
out=""
writeout=""
header_file=""
while [ "$#" -gt 0 ]; do
	case "$1" in
		--output) out="$2"; shift 2 ;;
		--write-out) writeout="$2"; shift 2 ;;
		--data-binary)
			case "$2" in @*) data="${2#@}" ;; *) data="" ;; esac
			shift 2 ;;
		--header)
			case "$2" in @*) header_file="${2#@}" ;; esac
			shift 2 ;;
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
if [ "${FAKE_CF_CURL_RC:-0}" != 0 ]; then
	exit "$FAKE_CF_CURL_RC"
fi
[ -z "$out" ] || cp "${FAKE_CF_RESPONSE_FILE:?}" "$out"
[ -z "$writeout" ] || printf '%s' "${FAKE_CF_HTTP_CODE:-200}"
exit 0
FAKE_CURL
chmod +x "$BIN/curl"

reset_gate() {
	rm -rf "$LOG" "$CAP" "$OUT" "$ERR"
	: > "$LOG"
	mkdir -p "$CAP"
	: > "$RESP"
	TOKEN_VAL=$SECRET
	ACCOUNT_VAL=$ACCOUNT
	GATEWAY_VAL=$GATEWAY
	MODEL_VAL=$MODEL
	SUMMARY_FILE=""
	HTTP_CODE=200
	CURL_RC=0
	LATEST_TAG=2026.12.0
	LATEST_SHA=735442ba3f83806cb7e9c350d94b1b3904de1638
	UPSTREAM_TAG=2026.12.2
	UPSTREAM_SHA=73fc76dfd2d2af8e9714d0b31fbb81b95e4f40df
}
set_model_response() {
	model_output="$1"
	jq -n --arg response "$model_output" \
		'{success:true,errors:[],messages:[],result:{response:$response}}' > "$RESP"
}
set_model_response_object() {
	jq -n --argjson response "$1" \
		'{success:true,errors:[],messages:[],result:{response:$response}}' > "$RESP"
}
set_model_response_choices_only() {
	jq -n --arg content "$1" \
		'{success:true,errors:[],messages:[],result:{choices:[{index:0,message:{role:"assistant",content:$content}}]}}' > "$RESP"
}
gate_run() {
	if [ -n "${SUMMARY_FILE:-}" ]; then
		env -i \
			PATH="$BIN:/usr/bin:/bin" HOME="${HOME:-/tmp}" TMPDIR="$TMP" \
			FAKE_CF_LOG="$LOG" FAKE_CF_RESPONSE_FILE="$RESP" FAKE_CF_CAPTURE_DIR="$CAP" \
			FAKE_CF_HTTP_CODE="${HTTP_CODE:-200}" FAKE_CF_CURL_RC="${CURL_RC:-0}" \
			CF_API_TOKEN="${TOKEN_VAL-}" CF_ACCOUNT_ID="${ACCOUNT_VAL-}" \
			CF_AI_GATEWAY_ID="${GATEWAY_VAL-}" CF_AI_MODEL="${MODEL_VAL-}" \
			sh ./scripts/ai-compatibility-gate.sh \
			--latest-tag "${LATEST_TAG:-2026.12.0}" \
			--latest-sha "${LATEST_SHA:-735442ba3f83806cb7e9c350d94b1b3904de1638}" \
			--upstream-tag "${UPSTREAM_TAG:-2026.12.2}" \
			--upstream-sha "${UPSTREAM_SHA:-73fc76dfd2d2af8e9714d0b31fbb81b95e4f40df}" \
			--change-summary-file "$SUMMARY_FILE"
	else
		env -i \
			PATH="$BIN:/usr/bin:/bin" HOME="${HOME:-/tmp}" TMPDIR="$TMP" \
			FAKE_CF_LOG="$LOG" FAKE_CF_RESPONSE_FILE="$RESP" FAKE_CF_CAPTURE_DIR="$CAP" \
			FAKE_CF_HTTP_CODE="${HTTP_CODE:-200}" FAKE_CF_CURL_RC="${CURL_RC:-0}" \
			CF_API_TOKEN="${TOKEN_VAL-}" CF_ACCOUNT_ID="${ACCOUNT_VAL-}" \
			CF_AI_GATEWAY_ID="${GATEWAY_VAL-}" CF_AI_MODEL="${MODEL_VAL-}" \
			sh ./scripts/ai-compatibility-gate.sh \
			--latest-tag "${LATEST_TAG:-2026.12.0}" \
			--latest-sha "${LATEST_SHA:-735442ba3f83806cb7e9c350d94b1b3904de1638}" \
			--upstream-tag "${UPSTREAM_TAG:-2026.12.2}" \
			--upstream-sha "${UPSTREAM_SHA:-73fc76dfd2d2af8e9714d0b31fbb81b95e4f40df}"
	fi
}
run_and_validate() {
	label="$1"
	gate_run > "$OUT" 2> "$ERR"
	result="$(sh "$VALIDATE" "$OUT")"
	if grep -Fq "$SECRET" "$OUT" "$ERR" "$LOG" 2>/dev/null ||
		grep -Fq "$SECRET" "$CAP/request.json" "$CAP/auth-header-present" 2>/dev/null; then
		bad "$label: Cloudflare token leaked into output/args/request"
	fi
	printf '%s\n' "$result"
}

# --- Success response and request format -------------------------------------
reset_gate
set_model_response '{"result":"PASS","reason":"no known compatibility issue"}'
result="$(run_and_validate "PASS case")"
	if [ "$result" = "PASS" ] &&
	jq -e --arg model "$MODEL" '
		.model == $model and
		(.input.max_tokens | type) == "number" and
		(.input.messages | length) == 2 and
		(.input.messages[0].role == "system") and
		(.input.messages[1].role == "user") and
		(.options == null)
	' "$CAP/request.json" >/dev/null 2>&1 &&
	[ -f "$CAP/auth-header-present" ] &&
	[ -f "$CAP/gateway-header-present" ] &&
	grep -Fq -- "--header @$TMP" "$LOG" &&
	! grep -Fq "$SECRET" "$LOG"; then
	ok "AI gate: PASS response parsed, request format valid, token not exposed"
else
	bad "AI gate: PASS response/request/security check failed: $result"
fi
if jq -e --arg evaluator "cloudflare-workers-ai/$MODEL" '
	. == {result:"PASS",reason:"no known compatibility issue",inputs_digest:.inputs_digest,evaluator:$evaluator} and
	(.inputs_digest | test("^sha256:[0-9a-f]{64}$"))
' "$OUT" >/dev/null 2>&1; then
	ok "AI gate: output matches strict Gate schema with evaluator and digest"
else
	bad "AI gate: output schema invalid: $(cat "$OUT")"
fi

# --- Object-valued result.response (Cloudflare parses JSON model output) -----
reset_gate
set_model_response_object '{"result":"PASS","reason":"object response parsed"}'
result="$(run_and_validate "object response")"
if [ "$result" = "PASS" ] &&
	jq -e '.result == "PASS" and .reason == "object response parsed"' "$OUT" >/dev/null 2>&1; then
	ok "AI gate: object-valued result.response accepted"
else
	bad "AI gate: object-valued result.response not accepted: $result"
fi

reset_gate
set_model_response_object '{"result":"UNCERTAIN","reason":"insufficient evidence"}'
result="$(run_and_validate "object UNCERTAIN")"
if [ "$result" = "UNCERTAIN" ] &&
	jq -e '.result == "UNCERTAIN" and .reason == "insufficient evidence"' "$OUT" >/dev/null 2>&1; then
	ok "AI gate: object-valued UNCERTAIN preserved"
else
	bad "AI gate: object-valued UNCERTAIN not preserved: $result"
fi

reset_gate
set_model_response_object '{"result":"PASS","reason":"x","extra":1}'
if [ "$(run_and_validate "object extra key")" = "UNCERTAIN" ]; then
	ok "AI gate: object response with extra keys rejected"
else
	bad "AI gate: object response with extra keys accepted"
fi

# --- Choices-only fallback response shape -----------------------------------
reset_gate
set_model_response_choices_only '{"result":"FAIL","reason":"choices fallback"}'
result="$(run_and_validate "choices fallback")"
if [ "$result" = "FAIL" ] &&
	jq -e '.result == "FAIL" and .reason == "choices fallback"' "$OUT" >/dev/null 2>&1; then
	ok "AI gate: choices message content fallback accepted"
else
	bad "AI gate: choices message content fallback failed: $result"
fi

# --- Change summary evidence injection and validation --------------------------
reset_gate
cat > "$TMP/summary.json" <<'JSON'
{"status":"ahead","ahead_by":1,"total_commits":1,"commits":[{"sha":"abcdef123456","message":"TUN-test: sample change"}],"files":["cmd/cloudflared/tunnel/cmd.go"],"file_count":1}
JSON
SUMMARY_FILE="$TMP/summary.json"
set_model_response '{"result":"PASS","reason":"summary reviewed"}'
result="$(run_and_validate "change summary")"
if [ "$result" = "PASS" ] &&
	jq -e '
		(.input.messages[1].content | contains("TUN-test: sample change")) and
		(.input.messages[1].content | contains("Project patched upstream files")) and
		(.input.messages[1].content | contains("Project patches (excerpt)")) and
		(.input.messages[1].content | contains("diff --git")) and
		(.input.messages[1].content | contains("cmd/cloudflared/tunnel/cmd.go")) and
		(.input.messages[0].content | contains("upstream change summary"))
	' "$CAP/request.json" >/dev/null 2>&1; then
	ok "AI gate: upstream change summary injected into model input"
else
	bad "AI gate: upstream change summary not injected: $result"
fi

reset_gate
printf 'not-json\n' > "$TMP/bad-summary.json"
SUMMARY_FILE="$TMP/bad-summary.json"
set_model_response '{"result":"PASS","reason":"must not be used"}'
if [ "$(run_and_validate "invalid change summary")" = "UNCERTAIN" ] && [ ! -s "$LOG" ]; then
	ok "AI gate: invalid change summary rejected before API call"
else
	bad "AI gate: invalid change summary reached API call"
fi

reset_gate
SUMMARY_FILE="$TMP/missing-summary.json"
set_model_response '{"result":"PASS","reason":"must not be used"}'
if [ "$(run_and_validate "missing change summary")" = "UNCERTAIN" ] && [ ! -s "$LOG" ]; then
	ok "AI gate: missing change summary rejected before API call"
else
	bad "AI gate: missing change summary reached API call"
fi

# --- FAIL / UNCERTAIN model states ------------------------------------------
reset_gate
set_model_response '{"result":"FAIL","reason":"known incompatibility"}'
result="$(run_and_validate "FAIL case")"
if [ "$result" = "FAIL" ]; then
	ok "AI gate: model FAIL accepted and preserved"
else
	bad "AI gate: FAIL not recognized: $result"
fi
reset_gate
set_model_response '{"result":"UNCERTAIN","reason":"insufficient evidence"}'
result="$(run_and_validate "UNCERTAIN case")"
if [ "$result" = "UNCERTAIN" ]; then
	ok "AI gate: model UNCERTAIN accepted"
else
	bad "AI gate: UNCERTAIN not recognized: $result"
fi

# --- Cloudflare/HTTP/timeout/empty/malformed failures ------------------------
reset_gate
printf '%s\n' '{"success":false,"errors":[{"code":1000,"message":"bad request"}],"messages":[],"result":{}}' > "$RESP"
if [ "$(run_and_validate "success=false")" = "UNCERTAIN" ]; then
	ok "AI gate: Cloudflare success=false -> UNCERTAIN"
else
	bad "AI gate: Cloudflare success=false not downgraded"
fi
for code in 400 401 403 429 500 503; do
	reset_gate
	set_model_response '{"result":"PASS","reason":"must not be used"}'
	HTTP_CODE=$code
	if [ "$(run_and_validate "HTTP $code")" = "UNCERTAIN" ]; then
		: # ok
	else
		bad "AI gate: HTTP $code not mapped to UNCERTAIN"
	fi
done
ok "AI gate: HTTP non-200 statuses -> UNCERTAIN"
reset_gate
set_model_response '{"result":"PASS","reason":"must not be used"}'
CURL_RC=28
if [ "$(run_and_validate "curl timeout")" = "UNCERTAIN" ]; then
	ok "AI gate: curl timeout/nonzero -> UNCERTAIN"
else
	bad "AI gate: curl timeout not downgraded"
fi
reset_gate
: > "$RESP"
if [ "$(run_and_validate "empty response")" = "UNCERTAIN" ]; then
	ok "AI gate: empty response -> UNCERTAIN"
else
	bad "AI gate: empty response not downgraded"
fi
reset_gate
printf 'not-json\n' > "$RESP"
if [ "$(run_and_validate "malformed response")" = "UNCERTAIN" ]; then
	ok "AI gate: malformed API JSON -> UNCERTAIN"
else
	bad "AI gate: malformed API JSON not downgraded"
fi
reset_gate
printf '%s\n' '{"success":true,"errors":[],"messages":[],"result":{}}' > "$RESP"
if [ "$(run_and_validate "missing result.response")" = "UNCERTAIN" ]; then
	ok "AI gate: missing result.response -> UNCERTAIN"
else
	bad "AI gate: missing result.response not downgraded"
fi

# --- Model output JSON / Gate schema failures --------------------------------
invalid_outputs='not-json
{}
{"result":"PASS"}
{"reason":"x"}
{"result":"PASS","reason":""}
{"result":"PASS","reason":"x","extra":1}
{"result":"MAYBE","reason":"x"}
{"result":1,"reason":"x"}'
invalid_ok=1
old_ifs=$IFS
IFS='
'
for model_output in $invalid_outputs; do
	IFS=$old_ifs
	reset_gate
	set_model_response "$model_output"
	if [ "$(run_and_validate "invalid model output")" != "UNCERTAIN" ]; then
		bad "AI gate: invalid model output accepted: $model_output"
		invalid_ok=0
	fi
	IFS='
'
done
IFS=$old_ifs
[ "$invalid_ok" = 1 ] && ok "AI gate: invalid model JSON/Gate schema -> UNCERTAIN"

# --- Missing/invalid configuration: no curl call, UNCERTAIN -----------------
config_ok=1
for var in CF_API_TOKEN CF_ACCOUNT_ID CF_AI_GATEWAY_ID CF_AI_MODEL; do
	reset_gate
	set_model_response '{"result":"PASS","reason":"must not be used"}'
	case "$var" in
		CF_API_TOKEN) TOKEN_VAL= ;;
		CF_ACCOUNT_ID) ACCOUNT_VAL= ;;
		CF_AI_GATEWAY_ID) GATEWAY_VAL= ;;
		CF_AI_MODEL) MODEL_VAL= ;;
	esac
	result="$(run_and_validate "missing $var")"
	if [ "$result" != "UNCERTAIN" ] || [ -s "$LOG" ] ||
		! jq -e '.evaluator == "not-configured"' "$OUT" >/dev/null 2>&1; then
		bad "AI gate: missing $var not fail-closed without API call"
		config_ok=0
	fi
done
[ "$config_ok" = 1 ] && ok "AI gate: missing configuration -> UNCERTAIN/not-configured without API call"

reset_gate
set_model_response '{"result":"PASS","reason":"must not be used"}'
ACCOUNT_VAL='bad account!'
if [ "$(run_and_validate "invalid account")" = "UNCERTAIN" ] && [ ! -s "$LOG" ]; then
	ok "AI gate: invalid configuration rejected before API call"
else
	bad "AI gate: invalid configuration reached API call"
fi

# --- Token never appears in errors/output even if API echoes it --------------
reset_gate
printf '{"success":false,"errors":[{"message":"echoed %s"}],"messages":[],"result":{}}\n' "$SECRET" > "$RESP"
if [ "$(run_and_validate "api echo token")" = "UNCERTAIN" ] &&
	! grep -Fq "$SECRET" "$OUT" "$ERR" "$LOG" 2>/dev/null; then
	ok "AI gate: Cloudflare error body/token not leaked"
else
	bad "AI gate: token leaked in error path"
fi

# --- Validator and workflow static contracts ---------------------------------
for spec in 'PASS|PASS' 'FAIL|FAIL' 'UNCERTAIN|UNCERTAIN' 'BLOCKER|BLOCKER'; do
	want="${spec%%|*}"
	printf '{"result":"%s","reason":"x","inputs_digest":"sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef","evaluator":"test-only"}\n' "$want" > "$TMP/validator.json"
	if [ "$(sh "$VALIDATE" "$TMP/validator.json")" != "$want" ]; then
		bad "AI gate validator: $want rejected"
	fi
done
ok "AI gate validator: PASS/FAIL/UNCERTAIN/BLOCKER schema values accepted"

AIW="$ROOT/.github/workflows/pipeline.yml"
workflow_ai_block() {
	awk -v job="ai-gate" '
		$0 ~ "^  " job ":$" { p=1; next }
		p && /^  [^[:space:]]/ { exit }
		p { print }
	' "$1"
}
aiw_block="$(workflow_ai_block "$AIW")"
aiw_events="$(awk '/^on:/{p=1;next} p && /^permissions:/{exit} p' "$AIW" |
	awk '/^  [A-Za-z_][A-Za-z0-9_-]*:/{k=$0; sub(/^  /,"",k); sub(/:.*/,"",k); print k}' | sort | tr '\n' ',' | sed 's/,$//')"
aiw_perms="$(awk '/^permissions:/{p=1;next} p && /^[^[:space:]]/{exit} p && NF {gsub(/^[[:space:]]+/,""); print}' "$AIW" | sort | tr '\n' ';')"
if [ "$aiw_events" = "pull_request,push,schedule,workflow_dispatch" ] && [ "$aiw_perms" = "contents: read;" ] &&
	printf '%s\n' "$aiw_block" | grep -q '^    permissions:$' &&
	printf '%s\n' "$aiw_block" | grep -q 'contents: read' &&
	! printf '%s\n' "$aiw_block" | grep -Eq ':[[:space:]]*write' &&
	! printf '%s\n' "$aiw_block" | grep -En 'docker (login|pull|build|push)|buildx build|gh release create|git tag|git push|update-latest|retag-formal|publish-release' >/dev/null; then
	ok "workflow contract: pipeline ai-gate job is read-only and has no formal writes"
else
	bad "workflow contract: pipeline ai-gate trigger/permissions/commands invalid: events=$aiw_events perms=$aiw_perms"
fi
if grep -Fq 'CF_API_TOKEN: ${{ secrets.CF_API_TOKEN }}' "$AIW" &&
	grep -Fq 'CF_ACCOUNT_ID: ${{ secrets.CF_ACCOUNT_ID }}' "$AIW" &&
	grep -Fq 'CF_AI_GATEWAY_ID: ${{ vars.CF_AI_GATEWAY_ID }}' "$AIW" &&
	grep -Fq 'CF_AI_MODEL: ${{ vars.CF_AI_MODEL }}' "$AIW" &&
	grep -Fq 'GH_TOKEN: ${{ secrets.GITHUB_TOKEN }}' "$AIW" &&
	! grep -Eq 'echo[[:space:]].*CF_API_TOKEN|printf[[:space:]].*CF_API_TOKEN' "$AIW"; then
	ok "workflow contract: Cloudflare secrets/vars injected via env and not echoed"
else
	bad "workflow contract: Cloudflare secrets/vars wiring invalid"
fi

if [ "$fail" -ne 0 ]; then
	echo "CI AI gate tests: FAILED" >&2
	exit 1
fi
echo "CI AI gate tests: OK"
