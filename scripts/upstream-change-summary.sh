#!/bin/sh
# Read-only upstream change summary for the AI compatibility gate.
# Fetches the GitHub compare API for two published stable tags and prints a
# bounded JSON summary (commit subjects and changed file paths).
# Never prints credentials.
set -eu

if [ "$#" -ne 2 ]; then
	echo "usage: $0 <latest_tag> <upstream_tag>" >&2
	exit 2
fi
latest_tag="$1"
upstream_tag="$2"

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
		'{status:"identical",latest_tag:$latest,upstream_tag:$upstream,total_commits:0,commits:[],file_count:0,files:[]}'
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

summary="$(gh api "repos/cloudflare/cloudflared/compare/${latest_tag}...${upstream_tag}" --jq '
	{
		status: .status,
		ahead_by: .ahead_by,
		total_commits: .total_commits,
		commits: ([.commits[]? | {sha: ((.sha // "")[0:12]), message: (((.commit.message // "") | split("\n")[0])[0:200])}] | .[0:50]),
		files: ([.files[]? | .filename] | .[0:150]),
		file_count: ((.files // []) | length)
	}
' 2>/dev/null)" || {
	echo "error: failed to fetch upstream compare summary" >&2
	exit 1
}
if ! printf '%s' "$summary" | jq -e '
	(type == "object") and
	(.status | type == "string") and
	(.total_commits | type == "number") and
	(.commits | type == "array") and
	(.files | type == "array") and
	(.file_count | type == "number")
' >/dev/null 2>&1; then
	echo "error: upstream compare summary is invalid" >&2
	exit 1
fi
printf '%s\n' "$summary"
