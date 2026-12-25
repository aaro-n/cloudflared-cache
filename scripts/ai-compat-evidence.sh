#!/bin/sh
# Build read-only AI compatibility evidence from the old image baseline and the
# current build. Outputs bounded JSON/context files consumed by
# scripts/ai-compatibility-gate.sh; never modifies the registry or repository.
set -eu

ROOT="$(cd "$(dirname "$0")/.." && pwd)"

baseline_status="none"
baseline_upstream_tag=""
baseline_upstream_commit=""
baseline_project_version=""
baseline_project_commit=""
upstream_tag=""
upstream_commit=""
current_project_version=""
current_project_commit=""
out_dir=""
while [ "$#" -gt 0 ]; do
	case "$1" in
		--baseline-status) [ "$#" -ge 2 ] || exit 2; baseline_status="$2"; shift 2 ;;
		--baseline-upstream-tag) [ "$#" -ge 2 ] || exit 2; baseline_upstream_tag="$2"; shift 2 ;;
		--baseline-upstream-commit) [ "$#" -ge 2 ] || exit 2; baseline_upstream_commit="$2"; shift 2 ;;
		--baseline-project-version) [ "$#" -ge 2 ] || exit 2; baseline_project_version="$2"; shift 2 ;;
		--baseline-project-commit) [ "$#" -ge 2 ] || exit 2; baseline_project_commit="$2"; shift 2 ;;
		--upstream-tag) [ "$#" -ge 2 ] || exit 2; upstream_tag="$2"; shift 2 ;;
		--upstream-commit) [ "$#" -ge 2 ] || exit 2; upstream_commit="$2"; shift 2 ;;
		--current-project-version) [ "$#" -ge 2 ] || exit 2; current_project_version="$2"; shift 2 ;;
		--current-project-commit) [ "$#" -ge 2 ] || exit 2; current_project_commit="$2"; shift 2 ;;
		--out-dir) [ "$#" -ge 2 ] || exit 2; out_dir="$2"; shift 2 ;;
		*) echo "error: unknown argument" >&2; exit 2 ;;
	esac
done

valid_tag() {
	printf '%s\n' "$1" | grep -Eq '^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$'
}
valid_sha() {
	printf '%s\n' "$1" | grep -Eq '^[0-9a-f]{40}([0-9a-f]{24})?$'
}
fail() {
	echo "error: $*" >&2
	exit 1
}

case "$baseline_status" in
	available | none | incomplete) ;;
	*) fail "invalid baseline status: $baseline_status" ;;
esac
[ -n "$upstream_tag" ] && valid_tag "$upstream_tag" || fail "invalid upstream tag"
[ -n "$upstream_commit" ] && valid_sha "$upstream_commit" || fail "invalid upstream commit"
[ -n "$current_project_version" ] && valid_tag "$current_project_version" || fail "invalid current project version"
[ -n "$current_project_commit" ] && valid_sha "$current_project_commit" || fail "invalid current project commit"
if [ "$baseline_status" = "available" ]; then
	[ -n "$baseline_upstream_tag" ] && valid_tag "$baseline_upstream_tag" || fail "invalid baseline upstream tag"
	[ -n "$baseline_upstream_commit" ] && valid_sha "$baseline_upstream_commit" || fail "invalid baseline upstream commit"
	[ -n "$baseline_project_version" ] && valid_tag "$baseline_project_version" || fail "invalid baseline project version"
	[ -n "$baseline_project_commit" ] && valid_sha "$baseline_project_commit" || fail "invalid baseline project commit"
fi
[ -n "$out_dir" ] || fail "--out-dir is required"
if ! command -v jq >/dev/null 2>&1; then
	fail "jq is required"
fi
mkdir -p "$out_dir"

if [ "$baseline_status" = "available" ]; then
	if ! "$ROOT/scripts/upstream-change-summary.sh" "$baseline_upstream_tag" "$upstream_tag" > "$out_dir/upstream-change-summary.json"; then
		fail "failed to build upstream change summary"
	fi
	if ! GITHUB_REPOSITORY="${GITHUB_REPOSITORY:?}" "$ROOT/scripts/project-change-summary.sh" "$baseline_project_commit" "$current_project_commit" > "$out_dir/project-change-summary.json"; then
		fail "failed to build project change summary"
	fi
else
	jq -n --arg bs "$baseline_status" --arg ut "$upstream_tag" \
		'{status:"no_baseline",baseline_status:$bs,upstream_tag:$ut,total_commits:0,commits:[],files:[],file_count:0,patched_files:[]}' \
		> "$out_dir/upstream-change-summary.json"
	jq -n --arg bs "$baseline_status" --arg to "$current_project_commit" \
		'{status:"no_baseline",baseline_status:$bs,from_commit:"",to_commit:$to,total_commits:0,commits:[],files:[],file_count:0,patches:[]}' \
		> "$out_dir/project-change-summary.json"
fi

# Current target upstream context: fetch only lines around project patch hunks
# for patched upstream files, so current-only evaluation has concrete evidence.
if [ -z "${GH_TOKEN:-}" ]; then
	fail "GH_TOKEN is required to fetch current upstream context"
fi
if ! command -v gh >/dev/null 2>&1; then
	fail "gh is required to fetch current upstream context"
fi
tmp="$(mktemp -d "${TMPDIR:-/tmp}/cfc-ai-evidence.XXXXXX")"
cleanup() { rm -rf "$tmp"; }
trap cleanup EXIT INT TERM
ranges="$tmp/ranges.tsv"
: > "$ranges"
awk '
	/^\+\+\+ b\// { file=$2; sub(/^b\//, "", file); next }
	/^@@ / {
		line=$0
		sub(/^@@ [^+]*\+/, "", line)
		split(line, a, /[ ,]/)
		start=a[1]+0
		count=a[2]+0
		if (count <= 0) count=1
		if (file != "" && start > 0) printf "%s\t%d\t%d\n", file, start, count
	}
' "$ROOT"/patches/*.patch > "$ranges"

body="$tmp/context.body"
: > "$body"
files="$(awk -F'\t' '!seen[$1]++ { print $1 }' "$ranges")"
for file in $files; do
	case "$file" in
		'' | /* | *..*) fail "invalid patched upstream path: $file" ;;
	esac
	raw="$tmp/raw"
	if ! gh api -H "Accept: application/vnd.github.raw" \
		"repos/cloudflare/cloudflared/contents/${file}?ref=${upstream_tag}" > "$raw" 2>/dev/null; then
		fail "failed to fetch target upstream context file: $file"
	fi
	total_lines="$(wc -l < "$raw" | tr -d ' ')"
	printf '### file: %s\n' "$file" >> "$body"
	while read -r start count; do
		begin=$((start - 8))
		[ "$begin" -ge 1 ] || begin=1
		end=$((start + count + 8))
		[ "$end" -le "$total_lines" ] || end="$total_lines"
		sed -n "${begin},${end}p" "$raw" | awk -v b="$begin" '{ printf "%d: %s\n", b + NR - 1, $0 }' >> "$body"
		printf '%s\n' '---' >> "$body"
	done <<RANGES
$(awk -F'\t' -v f="$file" '$1 == f { printf "%d %d\n", $2, $3 }' "$ranges")
RANGES
done

max_context_bytes=32768
context_file="$out_dir/current-upstream-context.txt"
body_size="$(wc -c < "$body" | tr -d ' ')"
if [ "$body_size" -le "$max_context_bytes" ]; then
	{
		printf 'status=complete\n'
		cat "$body"
	} > "$context_file"
else
	{
		printf 'status=truncated\n'
		head -c "$max_context_bytes" "$body" || true
	} > "$context_file"
fi
