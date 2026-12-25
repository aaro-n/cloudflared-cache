#!/bin/sh
# Bounded read-only project commit compare summary for the AI compatibility gate.
# Prints compact JSON; project code and commit messages stay untrusted evidence.
# Patch excerpts cover cache/ and patches/ production source only; *_test.go
# files stay in files/commits so large test additions cannot crowd out
# compatibility-relevant source evidence and trigger false truncation.
set -eu

if [ "$#" -ne 2 ]; then
	echo "usage: $0 <from_commit> <to_commit>" >&2
	exit 2
fi
from_commit="$1"
to_commit="$2"

valid_sha() {
	printf '%s\n' "$1" | grep -Eq '^[0-9a-f]{40}([0-9a-f]{24})?$'
}
if ! valid_sha "$from_commit" || ! valid_sha "$to_commit"; then
	echo "error: project commits must be full lowercase hexadecimal commits" >&2
	exit 2
fi

repo="${GITHUB_REPOSITORY:-}"
if ! printf '%s\n' "$repo" | grep -Eq '^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$'; then
	echo "error: GITHUB_REPOSITORY must be owner/repo" >&2
	exit 2
fi

if [ "$from_commit" = "$to_commit" ]; then
	jq -n --arg from "$from_commit" --arg to "$to_commit" \
		'{status:"identical",from_commit:$from,to_commit:$to,total_commits:0,commits:[],file_count:0,files:[],patches:[]}'
	exit 0
fi

if ! command -v jq >/dev/null 2>&1; then
	echo "error: jq is required" >&2
	exit 1
fi
if [ -z "${GH_TOKEN:-}" ]; then
	echo "error: GH_TOKEN is required to fetch project changes" >&2
	exit 1
fi
if ! command -v gh >/dev/null 2>&1; then
	echo "error: gh is required to fetch project changes" >&2
	exit 1
fi

max_bytes=24576
if ! raw="$(gh api "repos/${repo}/compare/${from_commit}...${to_commit}" 2>/dev/null)"; then
	echo "error: failed to fetch project compare summary" >&2
	exit 1
fi

build_summary() {
	commit_limit="$1"
	file_limit="$2"
	patch_limit="$3"
	patch_chars="$4"
	printf '%s' "$raw" | jq -c --arg from "$from_commit" --arg to "$to_commit" \
		--argjson cl "$commit_limit" --argjson fl "$file_limit" \
		--argjson pl "$patch_limit" --argjson pc "$patch_chars" '
		{
			status: ((.status // "unknown") | tostring),
			from_commit: $from,
			to_commit: $to,
			total_commits: ((.total_commits // 0) | tonumber),
			commits: ([.commits[]? | {sha: ((.sha // "")[0:12]), message: (((.commit.message // "") | split("\n")[0])[0:200])}] | .[0:$cl]),
			files: ([.files[]? | ((.filename // "")[0:512])] | .[0:$fl]),
			file_count: ((.files // []) | length),
			patches: ([.files[]? | select(((.filename // "") | test("^(cache/|patches/)")) and
				(((.filename // "") | test("_test\\.go$")) | not)) |
				{filename: ((.filename // "")[0:512]), status: ((.status // "") | tostring),
					additions: ((.additions // 0) | tonumber), deletions: ((.deletions // 0) | tonumber),
					patch: ((.patch // "")[0:$pc])}] | .[0:$pl])
		}
	' 2>/dev/null
}

if ! summary="$(build_summary 30 100 8 4000)"; then
	echo "error: project compare summary is invalid" >&2
	exit 1
fi
if [ "$(printf '%s' "$summary" | wc -c | tr -d ' ')" -gt "$max_bytes" ]; then
	if ! summary="$(build_summary 10 40 3 1500)"; then
		echo "error: project compare summary is invalid" >&2
		exit 1
	fi
	if ! summary="$(printf '%s' "$summary" | jq -c '. + {truncated:true,truncation_reason:"project summary exceeded total byte budget",patches:(.patches[0:3])}')"; then
		echo "error: project compare summary truncation failed" >&2
		exit 1
	fi
fi
if [ "$(printf '%s' "$summary" | wc -c | tr -d ' ')" -gt "$max_bytes" ]; then
	echo "error: project compare summary exceeds total byte budget" >&2
	exit 1
fi
printf '%s\n' "$summary"
