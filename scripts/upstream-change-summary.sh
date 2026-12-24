#!/bin/sh
# Read-only upstream change summary for the AI compatibility gate.
# Fetches the GitHub compare API for two published stable tags and prints a
# bounded JSON summary (commit subjects, changed file paths, and diffs for
# files touched by project patches). Never prints credentials.
set -eu

if [ "$#" -ne 2 ]; then
	echo "usage: $0 <latest_tag> <upstream_tag>" >&2
	exit 2
fi
latest_tag="$1"
upstream_tag="$2"
ROOT="$(cd "$(dirname "$0")/.." && pwd)"

valid_tag() {
	printf '%s\n' "$1" | grep -Eq '^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$'
}
if ! valid_tag "$latest_tag" || ! valid_tag "$upstream_tag"; then
	echo "error: tags must be x.y.z" >&2
	exit 2
fi

if ! command -v jq >/dev/null 2>&1; then
	echo "error: jq is required" >&2
	exit 1
fi

if [ "$latest_tag" = "$upstream_tag" ]; then
	jq -n --arg latest "$latest_tag" --arg upstream "$upstream_tag" \
		'{status:"identical",latest_tag:$latest,upstream_tag:$upstream,total_commits:0,commits:[],file_count:0,files:[],patched_files:[]}'
	exit 0
fi

if [ -z "${GH_TOKEN:-}" ]; then
	echo "error: GH_TOKEN is required to fetch upstream changes" >&2
	exit 1
fi
if ! command -v gh >/dev/null 2>&1; then
	echo "error: gh is required to fetch upstream changes" >&2
	exit 1
fi

patch_targets="$(grep -hE '^\+\+\+ b/' "$ROOT"/patches/*.patch 2>/dev/null | sed 's#^+++ b/##' | sort -u || true)"
targets_json="$(printf '%s\n' "$patch_targets" | jq -R . | jq -s .)"

max_summary_bytes=65536
if ! raw="$(gh api "repos/cloudflare/cloudflared/compare/${latest_tag}...${upstream_tag}" 2>/dev/null)"; then
	echo "error: failed to fetch upstream compare summary" >&2
	exit 1
fi
if ! summary="$(printf '%s' "$raw" | jq -c --argjson targets "$targets_json" '
	{
		status: .status,
		ahead_by: .ahead_by,
		total_commits: .total_commits,
		commits: ([.commits[]? | {sha: ((.sha // "")[0:12]), message: (((.commit.message // "") | split("\n")[0])[0:200])}] | .[0:50]),
		files: ([.files[]? | ((.filename // "")[0:512])] | .[0:150]),
		file_count: ((.files // []) | length),
		patched_files: ([.files[]? | select(.filename as $f | ($targets | index($f)) != null) |
			{filename: ((.filename // "")[0:512]), status: .status, additions: .additions, deletions: .deletions, patch: ((.patch // "")[0:6000])}])
	}
' 2>/dev/null)"; then
	echo "error: upstream compare summary is invalid" >&2
	exit 1
fi
# Total byte budget: if the normal bounded summary still exceeds the AI gate
# input budget, emit a deterministic reduced summary with an explicit truncation
# marker. The AI gate turns truncated=true into UNCERTAIN (fail-closed).
if [ "$(printf '%s' "$summary" | wc -c | tr -d ' ')" -gt "$max_summary_bytes" ]; then
	if ! summary="$(printf '%s' "$raw" | jq -c --argjson targets "$targets_json" '
		{
			status: .status,
			ahead_by: .ahead_by,
			total_commits: .total_commits,
			truncated: true,
			truncation_reason: "summary exceeded total byte budget",
			commits: ([.commits[]? | {sha: ((.sha // "")[0:12]), message: (((.commit.message // "") | split("\n")[0])[0:200])}] | .[0:20]),
			files: ([.files[]? | ((.filename // "")[0:512])] | .[0:50]),
			file_count: ((.files // []) | length),
			patched_files: ([.files[]? | select(.filename as $f | ($targets | index($f)) != null) |
				{filename: ((.filename // "")[0:512]), status: .status, additions: .additions, deletions: .deletions, patch: ((.patch // "")[0:2000])}] | .[0:5])
		}
	' 2>/dev/null)"; then
		echo "error: upstream compare summary is invalid" >&2
		exit 1
	fi
fi
if ! printf '%s' "$summary" | jq -e '
	(type == "object") and
	(.status | type == "string") and
	(.total_commits | type == "number") and
	(.commits | type == "array") and
	(.files | type == "array") and
	(.patched_files | type == "array") and
	(.file_count | type == "number") and
	((.truncated == null) or ((.truncated | type) == "boolean")) and
	((.truncation_reason == null) or (((.truncation_reason | type) == "string") and ((.truncation_reason | length) <= 200)))
' >/dev/null 2>&1; then
	echo "error: upstream compare summary is invalid" >&2
	exit 1
fi
if [ "$(printf '%s' "$summary" | wc -c | tr -d ' ')" -gt "$max_summary_bytes" ]; then
	echo "error: upstream compare summary exceeds total byte budget" >&2
	exit 1
fi
printf '%s\n' "$summary"
