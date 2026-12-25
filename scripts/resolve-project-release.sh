#!/bin/sh
# Read-only resolution of the latest formally published project Release.
# Outputs tag=<vX.Y.Z> and commit=<full commit> or status=no_project_release.
# Draft and prerelease releases are excluded; API or format failures fail closed.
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

JQ_QUERY='if type != "array" then error("releases response is not an array") else .[] | [(.draft | tostring), (.prerelease | tostring), (if .published_at == null then "" else (.published_at | tostring) end), (if .tag_name == null then "" else (.tag_name | tostring) end)] | @tsv end'
if ! ROWS="$(gh api --paginate --jq "$JQ_QUERY" "repos/${REPO}/releases?per_page=100")"; then
	echo "error: failed to query project Releases for $REPO" >&2
	echo "status=error" >&2
	exit 1
fi

if ! TAG="$(printf '%s\n' "$ROWS" | awk -F'\t' '
	BEGIN { bad = 0; best = ""; best_tag = "" }
	NF == 0 { next }
	NF != 4 { bad = 1; exit 1 }
	$1 != "true" && $1 != "false" { bad = 1; exit 1 }
	$2 != "true" && $2 != "false" { bad = 1; exit 1 }
	$3 != "" && $3 !~ /^[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]T/ { bad = 1; exit 1 }
	$1 == "false" && $2 == "false" && $3 == "" { bad = 1; exit 1 }
	$1 == "false" && $2 == "false" && $3 != "" {
		if ($4 !~ /^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$/) { bad = 1; exit 1 }
		if (best == "" || $3 > best || ($3 == best && $4 > best_tag)) {
			best = $3
			best_tag = $4
		}
	}
	END {
		if (bad) exit 1
		if (best_tag == "") { print "" } else { print best_tag }
	}
')"; then
	echo "error: malformed project Releases response for $REPO" >&2
	echo "status=error" >&2
	exit 1
fi
if [ -z "$TAG" ]; then
	echo "status=no_project_release"
	exit 0
fi

resolve_tag_commit() {
	tag="$1"
	if ! REF_JSON="$(gh api "repos/${REPO}/git/ref/tags/${tag}")"; then
		return 1
	fi
	type="$(printf '%s' "$REF_JSON" | jq -r '.object.type // empty')"
	sha="$(printf '%s' "$REF_JSON" | jq -r '.object.sha // empty')"
	depth=0
	while [ "$type" = "tag" ]; do
		depth=$((depth + 1))
		[ "$depth" -le 5 ] || return 1
		case "$sha" in
			'' | *[!0-9a-f]*) return 1 ;;
		esac
		if ! TAG_JSON="$(gh api "repos/${REPO}/git/tags/${sha}")"; then
			return 1
		fi
		type="$(printf '%s' "$TAG_JSON" | jq -r '.object.type // empty')"
		sha="$(printf '%s' "$TAG_JSON" | jq -r '.object.sha // empty')"
	done
	[ "$type" = "commit" ] || return 1
	case "$sha" in
		'' | *[!0-9a-f]*) return 1 ;;
	esac
	if [ "${#sha}" -ne 40 ] && [ "${#sha}" -ne 64 ]; then
		return 1
	fi
	printf '%s\n' "$sha"
}

if ! COMMIT="$(resolve_tag_commit "$TAG")"; then
	echo "error: failed to resolve commit for formal Release tag $TAG" >&2
	echo "status=error" >&2
	exit 1
fi

printf 'status=project_release_exists\n'
printf 'tag=%s\n' "$TAG"
printf 'commit=%s\n' "$COMMIT"
