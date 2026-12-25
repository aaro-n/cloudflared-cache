#!/bin/sh
# Shared image identity orchestration for pipeline test/candidate/release jobs.
# Paths: local build/load -> pre-push verify (labels + embedded binary) -> push
# tags -> per-tag raw manifest query (digest/size/media-type from raw bytes)
# -> pull by digest and re-verify -> image-identity-record-v2. Never treats a
# mutable tag as identity evidence.
set -eu

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
DOCKER="${DOCKER:-docker}"
GH="${GH:-gh}"
IMAGE_BINARY_PATH="/usr/local/bin/cloudflared"

TMP=""
cleanup() { [ -z "$TMP" ] || rm -rf "$TMP"; }
trap cleanup EXIT INT TERM

ii() {
	if [ -n "${IMAGEIDENTITY_BIN:-}" ]; then
		"$IMAGEIDENTITY_BIN" "$@"
	else
		(cd "$ROOT" && go run ./scripts/imageidentity/main.go "$@")
	fi
}
die() { echo "error: $*" >&2; exit 1; }
log() { echo "$*" >&2; }
usage() {
	echo "usage: image-identity.sh <verify-local|publish|verify-bundle|publish-release|parse-release-tag|resolve-base-image> [options]" >&2
	exit 2
}
new_tmp() {
	TMP="$(mktemp -d "${TMPDIR:-/tmp}/imageidentity.XXXXXX")"
}

# verify_image IMAGE MANIFEST MANIFEST_SHA SOURCE WORKDIR
# Verifies labels, config digest and the binary extracted from IMAGE. Prints the
# verified config digest on stdout; all diagnostics go to stderr.
verify_image() {
	img="$1"
	manifest="$2"
	msha="$3"
	source="$4"
	dir="$5"
	mkdir -p "$dir"
	labels="$dir/labels.json"
	extracted="$dir/extracted-binary"
	if ! "$DOCKER" image inspect --format '{{json .Config.Labels}}' "$img" >"$labels" 2>"$dir/inspect-labels.err"; then
		cat "$dir/inspect-labels.err" >&2
		die "cannot inspect labels for $img"
	fi
	config="$("$DOCKER" image inspect --format '{{.Id}}' "$img" 2>"$dir/inspect-id.err")" || {
		cat "$dir/inspect-id.err" >&2
		die "cannot inspect config digest for $img"
	}
	if ! ii verify-image -manifest "$manifest" -manifest-sha256 "$msha" -source "$source" \
		-image-reference "$img" -labels "$labels" -config-digest "$config"; then
		die "image label/config verification failed for $img"
	fi
	cid="$("$DOCKER" create --platform linux/amd64 "$img" 2>"$dir/create.err")" || {
		cat "$dir/create.err" >&2
		die "cannot create container for $img"
	}
	if ! "$DOCKER" cp "$cid:$IMAGE_BINARY_PATH" "$extracted" 2>"$dir/cp.err"; then
		cat "$dir/cp.err" >&2
		"$DOCKER" rm -f "$cid" >/dev/null 2>&1 || true
		die "cannot extract binary from $img"
	fi
	"$DOCKER" rm -f "$cid" >/dev/null 2>&1 || true
	if ! ii verify-binary -manifest "$manifest" -manifest-sha256 "$msha" -binary "$extracted"; then
		die "binary inside $img does not match manifest output"
	fi
	printf '%s\n' "$config"
}

parse_push_meta() {
	sed -n 's/.*digest: \(sha256:[0-9a-f]\{64\}\) size: \([0-9][0-9]*\).*/\1 \2/p' "$1" | head -n 1
}

check_tag() {
	tag="$1"
	case "$tag" in
		'' | *" "* | *"	"* | *@*)
			die "invalid tag reference: $tag"
			;;
	esac
	case "$tag" in
		*:*) ;;
		*) die "tag reference must include repository and tag: $tag" ;;
	esac
	repo="${tag%:*}"
	tpart="${tag#"$repo:"}"
	case "$repo" in
		'' | /* | */ | *//* | *..*)
			die "invalid repository in tag reference: $tag"
			;;
	esac
	case "$repo" in
		*[!A-Za-z0-9._/-]*) die "invalid repository in tag reference: $tag" ;;
	esac
	case "$tpart" in
		'' | [!A-Za-z0-9_]* | *[!A-Za-z0-9._-]*)
			die "invalid tag in tag reference: $tag"
			;;
	esac
	if [ "${#tpart}" -gt 128 ]; then
		die "tag in tag reference is too long: $tag"
	fi
}


cmd_verify_local() {
	image=""
	manifest=""
	msha=""
	source=""
	while [ $# -gt 0 ]; do
		case "$1" in
			--image) [ $# -ge 2 ] || die "missing value for --image"; image="$2"; shift 2 ;;
			--manifest) [ $# -ge 2 ] || die "missing value for --manifest"; manifest="$2"; shift 2 ;;
			--manifest-sha256) [ $# -ge 2 ] || die "missing value for --manifest-sha256"; msha="$2"; shift 2 ;;
			--source) [ $# -ge 2 ] || die "missing value for --source"; source="$2"; shift 2 ;;
			*) die "unknown verify-local argument: $1" ;;
		esac
	done
	[ -n "$image" ] && [ -n "$manifest" ] && [ -n "$msha" ] && [ -n "$source" ] ||
		die "verify-local requires --image, --manifest, --manifest-sha256 and --source"
	new_tmp
	verify_image "$image" "$manifest" "$msha" "$source" "$TMP/local"
}

cmd_verify_bundle() {
	manifest=""
	msha=""
	record=""
	binary=""
	sums=""
	while [ $# -gt 0 ]; do
		case "$1" in
			--manifest) [ $# -ge 2 ] || die "missing value for --manifest"; manifest="$2"; shift 2 ;;
			--manifest-sha256) [ $# -ge 2 ] || die "missing value for --manifest-sha256"; msha="$2"; shift 2 ;;
			--record) [ $# -ge 2 ] || die "missing value for --record"; record="$2"; shift 2 ;;
			--binary) [ $# -ge 2 ] || die "missing value for --binary"; binary="$2"; shift 2 ;;
			--sums) [ $# -ge 2 ] || die "missing value for --sums"; sums="$2"; shift 2 ;;
			*) die "unknown verify-bundle argument: $1" ;;
		esac
	done
	[ -n "$manifest" ] && [ -n "$msha" ] && [ -n "$record" ] && [ -n "$binary" ] && [ -n "$sums" ] ||
		die "verify-bundle requires --manifest, --manifest-sha256, --record, --binary and --sums"
	ii verify-bundle -manifest "$manifest" -manifest-sha256 "$msha" \
		-record "$record" -binary "$binary" -sums "$sums"
}

cmd_publish() {
	local_image=""
	manifest=""
	msha=""
	source=""
	binary=""
	out_record=""
	tags=""
	while [ $# -gt 0 ]; do
		case "$1" in
			--local-image) [ $# -ge 2 ] || die "missing value for --local-image"; local_image="$2"; shift 2 ;;
			--manifest) [ $# -ge 2 ] || die "missing value for --manifest"; manifest="$2"; shift 2 ;;
			--manifest-sha256) [ $# -ge 2 ] || die "missing value for --manifest-sha256"; msha="$2"; shift 2 ;;
			--source) [ $# -ge 2 ] || die "missing value for --source"; source="$2"; shift 2 ;;
			--binary) [ $# -ge 2 ] || die "missing value for --binary"; binary="$2"; shift 2 ;;
			--out-record) [ $# -ge 2 ] || die "missing value for --out-record"; out_record="$2"; shift 2 ;;
			--tag) [ $# -ge 2 ] || die "missing value for --tag"; tags="$tags
$2"; shift 2 ;;
			*) die "unknown publish argument: $1" ;;
		esac
	done
	[ -n "$local_image" ] && [ -n "$manifest" ] && [ -n "$msha" ] && [ -n "$source" ] &&
		[ -n "$binary" ] && [ -n "$out_record" ] && [ -n "$tags" ] ||
		die "publish requires --local-image, --manifest, --manifest-sha256, --source, --binary, --tag and --out-record"
	if [ -d "$out_record" ]; then
		die "refusing to overwrite directory as record output: $out_record"
	fi
	rm -f -- "$out_record"

	# Validate tags and shared repository before any verification/push.
	old_ifs="$IFS"
	IFS='
'
	first_repo=""
	for tag in $tags; do
		check_tag "$tag"
		repo="${tag%:*}"
		if [ -z "$first_repo" ]; then
			first_repo="$repo"
		elif [ "$repo" != "$first_repo" ]; then
			die "all published tags must share one repository: $tag"
		fi
	done
	IFS="$old_ifs"

	local_repo="${local_image%@*}"
	local_last="${local_repo##*/}"
	case "$local_last" in
		*:*) local_repo="${local_repo%:*}" ;;
	esac
	if [ "$first_repo" != "$local_repo" ]; then
		die "published tag repository $first_repo does not match local image repository $local_repo"
	fi

	if ! ii verify-binary -manifest "$manifest" -manifest-sha256 "$msha" -binary "$binary" \
		-expected-name "${binary##*/}"; then
		die "collected binary does not match manifest before publish"
	fi

	new_tmp
	if ! config_digest="$(verify_image "$local_image" "$manifest" "$msha" "$source" "$TMP/local")"; then
		die "pre-push local image verification failed for $local_image"
	fi

	digest=""
	manifest_size=""
	pushed=""
	idx=0
	old_ifs="$IFS"
	IFS='
'
	for tag in $tags; do
		idx=$((idx + 1))
		out="$TMP/push-$idx.out"
		if ! "$DOCKER" push "$tag" >"$out" 2>&1; then
			cat "$out" >&2
			die "image push failed for $tag; already pushed tags:${pushed:- none}"
		fi
		pushed="$pushed $tag"
		meta="$(parse_push_meta "$out")"
		if [ -z "$meta" ]; then
			cat "$out" >&2
			die "push output missing digest/size for $tag; already pushed tags:$pushed; registry may contain the pushed image"
		fi
		cand="${meta%% *}"
		cand_size="${meta#* }"
		if [ -z "$digest" ]; then
			digest="$cand"
			manifest_size="$cand_size"
		elif [ "$cand" != "$digest" ] || [ "$cand_size" != "$manifest_size" ]; then
			die "push digest/size mismatch for $tag: got $cand size=$cand_size want $digest size=$manifest_size; already pushed tags:$pushed"
		fi
		log "pushed $tag digest=$digest size=$manifest_size"
	done
	IFS="$old_ifs"

	media=""
	idx=0
	old_ifs="$IFS"
	IFS='
'
	for tag in $tags; do
		idx=$((idx + 1))
		raw="$TMP/raw-manifest-$idx.json"
		if ! "$DOCKER" buildx imagetools inspect --raw "$tag" >"$raw" 2>"$TMP/raw-$idx.err"; then
			cat "$TMP/raw-$idx.err" >&2
			die "registry raw manifest query failed for $tag after push; pushed tags:$pushed digest=$digest"
		fi
		if ! mt="$(ii verify-raw-manifest -raw-manifest "$raw" -tag "$tag" -expected-digest "$digest" -expected-size "$manifest_size")"; then
			die "raw manifest verification failed for $tag; pushed tags:$pushed digest=$digest"
		fi
		[ -n "$mt" ] || die "empty registry media type for $tag; pushed tags:$pushed digest=$digest"
		if [ -z "$media" ]; then
			media="$mt"
		elif [ "$mt" != "$media" ]; then
			die "media type mismatch for $tag: got $mt want $media; pushed tags:$pushed digest=$digest"
		fi
	done
	ref="$first_repo@$digest"
	IFS="$old_ifs"

	if ! "$DOCKER" pull --platform linux/amd64 "$ref" >"$TMP/pull.out" 2>&1; then
		cat "$TMP/pull.out" >&2
		die "pull by digest failed for $ref; pushed tags:$pushed digest=$digest"
	fi
	if ! pulled_config="$(verify_image "$ref" "$manifest" "$msha" "$source" "$TMP/pulled")"; then
		die "pulled image verification failed for $ref; pushed tags:$pushed digest=$digest"
	fi
	if [ "$pulled_config" != "$config_digest" ]; then
		die "pulled image config digest $pulled_config does not match local $config_digest; pushed tags:$pushed digest=$digest"
	fi

	set -- record -manifest "$manifest" -manifest-sha256 "$msha" -source "$source" \
		-config-digest "$config_digest" -image-digest "$digest" -image-reference "$ref" \
		-media-type "$media" -out "$out_record"
	old_ifs="$IFS"
	IFS='
'
	for tag in $tags; do
		set -- "$@" -tag "$tag"
	done
	IFS="$old_ifs"
	if ! ii "$@"; then
		die "image identity record creation failed after push; pushed tags:$pushed digest=$digest"
	fi
	if ! ii verify-record -manifest "$manifest" -manifest-sha256 "$msha" \
		-record "$out_record" -binary "$binary"; then
		die "generated image identity record failed verification; pushed tags:$pushed digest=$digest"
	fi
	printf 'image_digest=%s\n' "$digest"
}

record_digest() {
	sed -n 's/^[[:space:]]*"digest": "\(sha256:[0-9a-f]\{64\}\)".*/\1/p' "$1" | tail -n 1
}

gh_run() {
	gh_cmd="$1"
	shift
	if [ -n "${GITHUB_REPOSITORY:-}" ]; then
		"$GH" release "$gh_cmd" "$@" --repo "$GITHUB_REPOSITORY"
	else
		"$GH" release "$gh_cmd" "$@"
	fi
}

cmd_parse_release_tag() {
	release_tag=""
	while [ $# -gt 0 ]; do
		case "$1" in
			--tag) [ $# -ge 2 ] || die "missing value for --tag"; release_tag="$2"; shift 2 ;;
			*) die "unknown parse-release-tag argument: $1" ;;
		esac
	done
	[ -n "$release_tag" ] || die "parse-release-tag requires --tag"
	case "$release_tag" in
		v*) ;;
		*) die "invalid release tag format (want v<upstream>-cache.<rev>): $release_tag" ;;
	esac
	rest="${release_tag#v}"
	case "$rest" in
		*-cache.*) ;;
		*) die "invalid release tag format (want v<upstream>-cache.<rev>): $release_tag" ;;
	esac
	upstream="${rest%-cache.*}"
	rev="${rest##*-cache.}"
	[ -n "$upstream" ] && [ -n "$rev" ] || die "invalid release tag format (empty upstream or revision): $release_tag"
	case "$upstream" in
		*-cache.* | *..*) die "invalid release tag format (ambiguous delimiter or dot segment): $release_tag" ;;
	esac
	case "$upstream" in
		'' | [!A-Za-z0-9]* | *[!A-Za-z0-9._+-]* | *[._+-]) die "invalid upstream tag in release tag: $release_tag" ;;
	esac
	[ "${#upstream}" -le 64 ] || die "upstream tag too long in release tag: $release_tag"
	case "$rev" in
		'' | *[!0-9]* | 0*) die "invalid release revision (want positive decimal n, no leading zero): $release_tag" ;;
	esac
	[ "${#rev}" -le 64 ] || die "release revision too long: $release_tag"
	[ "${#release_tag}" -le 128 ] || die "release tag too long: $release_tag"
	[ "v${upstream}-cache.${rev}" = "$release_tag" ] || die "non-canonical release tag: $release_tag"
	printf 'upstream_tag=%s\ncache_rev=%s\n' "$upstream" "$rev"
}

cmd_publish_release() {
	release_tag=""
	manifest=""
	msha=""
	record=""
	binary=""
	sums=""
	while [ $# -gt 0 ]; do
		case "$1" in
			--tag) [ $# -ge 2 ] || die "missing value for --tag"; release_tag="$2"; shift 2 ;;
			--manifest) [ $# -ge 2 ] || die "missing value for --manifest"; manifest="$2"; shift 2 ;;
			--manifest-sha256) [ $# -ge 2 ] || die "missing value for --manifest-sha256"; msha="$2"; shift 2 ;;
			--record) [ $# -ge 2 ] || die "missing value for --record"; record="$2"; shift 2 ;;
			--binary) [ $# -ge 2 ] || die "missing value for --binary"; binary="$2"; shift 2 ;;
			--sums) [ $# -ge 2 ] || die "missing value for --sums"; sums="$2"; shift 2 ;;
			*) die "unknown publish-release argument: $1" ;;
		esac
	done
	[ -n "$release_tag" ] && [ -n "$manifest" ] && [ -n "$msha" ] && [ -n "$record" ] &&
		[ -n "$binary" ] && [ -n "$sums" ] ||
		die "publish-release requires --tag, --manifest, --manifest-sha256, --record, --binary and --sums"
	if ! ii verify-bundle -manifest "$manifest" -manifest-sha256 "$msha" \
		-record "$record" -binary "$binary" -sums "$sums"; then
		die "release bundle verification failed before upload for $release_tag; no release operation attempted"
	fi
	digest="$(record_digest "$record" || true)"
	digest="${digest:-unknown}"
	if gh_run view "$release_tag" >/dev/null 2>&1; then
		if ! gh_run upload "$release_tag" "$binary" "$manifest" "$record" "$sums" --clobber; then
			die "GitHub Release asset upload failed for $release_tag; image already pushed and verified (digest=$digest); release state incomplete"
		fi
	else
		if ! gh_run create "$release_tag" "$binary" "$manifest" "$record" "$sums" --generate-notes; then
			die "GitHub Release creation failed for $release_tag; image already pushed and verified (digest=$digest); release state incomplete"
		fi
	fi
	new_tmp
	dl="$TMP/download"
	mkdir -p "$dl"
	if ! gh_run download "$release_tag" --dir "$dl"; then
		die "GitHub Release post-download verification failed for $release_tag; release was created/updated but assets could not be retrieved (digest=$digest)"
	fi
	if ! ii verify-bundle -manifest "$dl/${manifest##*/}" -manifest-sha256 "$msha" \
		-record "$dl/${record##*/}" -binary "$dl/${binary##*/}" -sums "$dl/${sums##*/}"; then
		die "GitHub Release post-download verification failed for $release_tag; release was created/updated but downloaded assets do not match the verified bundle (digest=$digest)"
	fi
	log "published release $release_tag assets verified"
}

cmd_resolve_base_image() {
	tag=""
	while [ $# -gt 0 ]; do
		case "$1" in
			--tag) [ $# -ge 2 ] || die "missing value for --tag"; tag="$2"; shift 2 ;;
			*) die "unknown resolve-base-image argument: $1" ;;
		esac
	done
	[ -n "$tag" ] || die "resolve-base-image requires --tag"
	case "$tag" in
		*[!0-9.]* | .* | *. | *..*) die "invalid upstream tag for base image resolution: $tag" ;;
	esac
	image="cloudflare/cloudflared:${tag}"
	"$DOCKER" pull --platform linux/amd64 "$image" >&2 || die "failed to pull official base image: $image"
	platform="$("$DOCKER" image inspect --format '{{.Os}}/{{.Architecture}}' "$image" 2>/dev/null || true)"
	[ "$platform" = "linux/amd64" ] ||
		die "official base image $image platform must be linux/amd64, got '${platform:-unknown}'"
	tags="$("$DOCKER" image inspect --format '{{range .RepoTags}}{{println .}}{{end}}' "$image" 2>/dev/null || true)"
	if ! printf '%s\n' "$tags" | grep -qxF "$image"; then
		die "pulled base image does not expose expected tag: $image"
	fi
	digests="$("$DOCKER" image inspect --format '{{range .RepoDigests}}{{println .}}{{end}}' "$image" 2>/dev/null || true)"
	digest=""
	count=0
	for d in $digests; do
		case "$d" in
			cloudflare/cloudflared@sha256:*) ;;
			*) continue ;;
		esac
		hex="${d#cloudflare/cloudflared@sha256:}"
		case "$hex" in
			'' | *[!0-9a-f]*) die "invalid official base image RepoDigest: $d" ;;
		esac
		[ "${#hex}" -eq 64 ] || die "invalid official base image RepoDigest: $d"
		count=$((count + 1))
		if [ -n "$digest" ] && [ "$digest" != "$d" ]; then
			die "multiple different official base image RepoDigests found for $image"
		fi
		digest="$d"
	done
	[ "$count" -eq 1 ] || die "expected exactly one official base image RepoDigest for $image, got $count"
	ref_platform="$("$DOCKER" image inspect --format '{{.Os}}/{{.Architecture}}' "$digest" 2>/dev/null || true)"
	[ "$ref_platform" = "linux/amd64" ] ||
		die "resolved base image $digest platform must be linux/amd64, got '${ref_platform:-unknown}'"
	tag_id="$("$DOCKER" image inspect --format '{{.Id}}' "$image" 2>/dev/null || true)"
	ref_id="$("$DOCKER" image inspect --format '{{.Id}}' "$digest" 2>/dev/null || true)"
	[ -n "$tag_id" ] && [ "$tag_id" = "$ref_id" ] ||
		die "base image digest $digest does not resolve to the pulled tag image $image"
	printf 'CLOUDFLARED_IMAGE=%s\n' "$digest"
}

[ $# -ge 1 ] || usage
cmd="$1"
shift
case "$cmd" in
	verify-local) cmd_verify_local "$@" ;;
	publish) cmd_publish "$@" ;;
	verify-bundle) cmd_verify_bundle "$@" ;;
	publish-release) cmd_publish_release "$@" ;;
	parse-release-tag) cmd_parse_release_tag "$@" ;;
	resolve-base-image) cmd_resolve_base_image "$@" ;;
	*) usage ;;
esac
