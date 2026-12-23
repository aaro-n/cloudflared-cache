#!/bin/sh
# Library used by scripts/upstream-watch.sh. It runs the fixed production
# compatibility gate with a timeout and maps any failure, timeout, empty or
# invalid output to UNCERTAIN. No stderr from the evaluator is echoed so a
# future evaluator cannot leak credentials or unbounded output.
#
# Callers set ROOT to the repository root before sourcing this file.

run_ai_gate() {
	gate="$1"
	shift
	AI_GATE_RESULT="UNCERTAIN"
	AI_GATE_REASON="evaluator not configured or did not produce a valid result"
	AI_GATE_EVALUATOR=""

	gate_tmp="$(mktemp -d "${TMPDIR:-/tmp}/cfc-ai-gate.XXXXXX")"
	gate_out="$gate_tmp/out.json"
	gate_err="$gate_tmp/err.log"
	gate_rc=0
	if command -v timeout >/dev/null 2>&1; then
		timeout "${AI_GATE_TIMEOUT_SECONDS:-15}" "$gate" "$@" >"$gate_out" 2>"$gate_err" || gate_rc=$?
	else
		"$gate" "$@" >"$gate_out" 2>"$gate_err" || gate_rc=$?
	fi
	if [ "$gate_rc" -ne 0 ]; then
		AI_GATE_REASON="AI gate failed or timed out (exit $gate_rc)"
		rm -rf "$gate_tmp"
		return 0
	fi
	if [ ! -s "$gate_out" ]; then
		AI_GATE_REASON="AI gate produced empty output"
		rm -rf "$gate_tmp"
		return 0
	fi
	if ! validated="$(sh "${ROOT:?}/scripts/ai-gate-validate.sh" "$gate_out" 2>/dev/null)"; then
		AI_GATE_REASON="AI gate output failed schema validation"
		rm -rf "$gate_tmp"
		return 0
	fi
	case "$validated" in
		PASS | FAIL | BLOCKER | UNCERTAIN) ;;
		*)
			AI_GATE_REASON="AI gate result is invalid"
			rm -rf "$gate_tmp"
			return 0
			;;
	esac
	AI_GATE_RESULT="$validated"
	AI_GATE_REASON="$(jq -r '.reason' "$gate_out" 2>/dev/null || true)"
	AI_GATE_EVALUATOR="$(jq -r '.evaluator' "$gate_out" 2>/dev/null || true)"
	rm -rf "$gate_tmp"
	return 0
}
