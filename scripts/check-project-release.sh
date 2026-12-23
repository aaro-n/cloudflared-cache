#!/bin/sh
# Read-only check for whether the current repository has any formally published
# GitHub Release. Draft and prerelease releases (including Candidate RC
# Pre-releases) do not count. API or response failures fail closed.
set -eu

REPO="${GITHUB_REPOSITORY:-}"
if [ -z "$REPO" ]; then
	echo "error: GITHUB_REPOSITORY is required" >&2
	echo "status=error" >&2
	exit 1
fi
if ! printf '%s\n' "$REPO" | grep -Eq '^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$'; then
	echo "error: GITHUB_REPOSITORY must be owner/repo" >&2
	echo "status=error" >&2
	exit 1
fi
if ! command -v gh >/dev/null 2>&1; then
	echo "error: gh CLI is required" >&2
	echo "status=error" >&2
	exit 1
fi

JQ_QUERY='if type != "array" then error("releases response is not an array") else .[] | [(.draft | tostring), (.prerelease | tostring), (if .published_at == null then "" else (.published_at | tostring) end)] | @tsv end'
if ! ROWS="$(gh api --paginate --jq "$JQ_QUERY" "repos/${REPO}/releases?per_page=100")"; then
	echo "error: failed to query project Releases for $REPO" >&2
	echo "status=error" >&2
	exit 1
fi

# Validate every row and require a publication timestamp on a formally
# published release (draft=false, prerelease=false).
if ! printf '%s\n' "$ROWS" | awk -F'\t' '
	BEGIN { bad = 0 }
	NF == 0 { next }
	NF != 3 { bad = 1; exit 1 }
	$1 != "true" && $1 != "false" { bad = 1; exit 1 }
	$2 != "true" && $2 != "false" { bad = 1; exit 1 }
	$3 != "" && $3 != "null" && $3 !~ /^[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]T/ { bad = 1; exit 1 }
	$1 == "false" && $2 == "false" && ($3 == "" || $3 == "null") { bad = 1; exit 1 }
	END { exit bad }
' >/dev/null; then
	echo "error: malformed project Releases response for $REPO" >&2
	echo "status=error" >&2
	exit 1
fi

STATUS="$(printf '%s\n' "$ROWS" | awk -F'\t' '
	NF == 3 && $1 == "false" && $2 == "false" && $3 != "" && $3 != "null" { found = 1 }
	END { print (found ? "project_release_exists" : "no_project_release") }
')"
printf 'status=%s\n' "$STATUS"
