#!/bin/sh
# Offline contract tests for the Candidate -> Promote release flow.
# Verifies workflow triggers, permissions, Environment gating, step ordering,
# fail-closed behavior and channel isolation using extracted run blocks with
# fake git/gh/candidaterecord. Legacy release-image.yml is quarantined: its
# remote disable is P0-A external evidence that cannot be verified locally.
set -eu
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"
TMP="$(mktemp -d "${TMPDIR:-/tmp}/cfc-release-workflow.XXXXXX")"
cleanup() { rm -rf "$TMP"; }
trap cleanup EXIT INT TERM
fail=0
ok() { printf 'ok - %s\n' "$1"; }
bad() { printf 'not ok - %s\n' "$1" >&2; fail=1; }
TW="$ROOT/.github/workflows/pipeline.yml"
CW="$TW"
PW="$TW"
LW="$ROOT/.github/workflows/release-image.yml"
top_perms() {
	awk '/^permissions:/{p=1;next} p && /^[^[:space:]]/{exit} p{gsub(/^[[:space:]]+/,""); print}' "$1"
}
job_block() {
	awk -v job="$1" '
		$0 ~ "^  " job ":$" { p=1; next }
		p && /^  [^[:space:]]/ { exit }
		p { print }
	' "$2"
}
job_perms() {
	awk -v job="$1" '
		$0 ~ "^  " job ":$" { b=1; next }
		b && /^  [^[:space:]]/ { exit }
		b && /^    permissions:/ { p=1; next }
		p && /^    [^[:space:]]/ { exit }
		p { gsub(/^[[:space:]]+/,""); print }
	' "$2" | sort | tr '\n' ';'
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
on_events_of() {
	awk '/^on:/{p=1;next} p && /^permissions:/{exit} p' "$1" |
		awk '/^  [A-Za-z_][A-Za-z0-9_-]*:/{k=$0; sub(/^  /,"",k); sub(/:.*/,"",k); print k}' |
		sort | tr '\n' ',' | sed 's/,$//'
}
dispatch_inputs_of() {
	awk '/^on:/{p=1;next} p && /^permissions:/{exit} p' "$1" |
		awk '/^    inputs:/{p=1;next} p && /^      [A-Za-z0-9_-]+:/{k=$0; sub(/^      /,"",k); sub(/:.*/,"",k); print k}' |
		sort | tr '\n' ',' | sed 's/,$//'
}
# --- verify.sh references exist (new test must be wired into the gate) ---
verify_refs="$(awk '/^run_isolated sh \.\/scripts\/test-ci-/{print $NF}' "$ROOT/scripts/verify.sh")"
verify_missing=""
for ref in $verify_refs; do
	[ -f "$ROOT/$ref" ] || verify_missing="$verify_missing $ref"
done
if [ -z "$verify_missing" ] &&
	printf '%s\n' "$verify_refs" | grep -Fqx './scripts/test-ci-release-workflow.sh' &&
	printf '%s\n' "$verify_refs" | grep -Fqx './scripts/test-ci-upstream-selection.sh'; then
	ok "verify gate: all referenced CI test scripts exist including upstream selection and release workflow"
else
	bad "verify gate: missing or unreferenced CI test scripts:${verify_missing}"
fi
# --- Candidate build triggers and channel isolation ---
cand_on="$(awk '/^on:/{p=1;next} p && /^permissions:/{exit} p' "$CW")"
cand_events="$(on_events_of "$CW")"
cand_inputs="$(dispatch_inputs_of "$CW")"
cand_block="$(job_block candidate "$CW")"
if printf '%s\n' "$cand_events" | tr ',' '\n' | grep -Fxq 'workflow_dispatch' &&
	[ "$cand_inputs" = "candidate_version,mode" ] &&
	printf '%s\n' "$cand_on" | grep -Fq 'candidate' &&
	printf '%s\n' "$cand_on" | grep -Fq 'promote' &&
	printf '%s\n' "$cand_on" | grep -Fq 'recover' &&
	printf '%s\n' "$cand_on" | grep -Fq 'latest' &&
	! printf '%s\n' "$cand_on" | grep -Eq 'upstream_(version|tag|commit)' &&
	printf '%s\n' "$cand_block" | grep -Fq "publish_target == 'candidate'" &&
	printf '%s\n' "$cand_block" | grep -Fq "github.event_name == 'workflow_dispatch'" &&
	printf '%s\n' "$cand_block" | grep -Fq "github.ref == 'refs/heads/main'"; then
	ok "candidate workflow: manual mode=candidate on main only; no manual upstream version input"
else
	bad "candidate workflow: triggers/inputs/job gate allow non-manual candidate or upstream reselection"
fi
cand_fixture_bad=0
for extra in pull_request_target merge_group repository_dispatch; do
	printf 'on:\n  workflow_dispatch:\n  %s:\npermissions:\n  contents: read\n' "$extra" > "$TMP/cand-events-$extra.yml"
	events="$(on_events_of "$TMP/cand-events-$extra.yml")"
	if [ "$events" = "workflow_dispatch" ] || ! printf '%s\n' "$events" | tr ',' '\n' | grep -Fxq "$extra"; then
		bad "candidate trigger parser: extra event $extra was not detected (events=$events)"
		cand_fixture_bad=1
	fi
done
cat > "$TMP/cand-bad-input.yml" <<'EOF'
on:
  workflow_dispatch:
    inputs:
      candidate_version:
        required: true
      upstream_version:
        required: false
permissions:
  contents: read
EOF
cand_bad_inputs="$(dispatch_inputs_of "$TMP/cand-bad-input.yml")"
if [ "$cand_bad_inputs" = "candidate_version" ] ||
	! printf '%s\n' "$cand_bad_inputs" | tr ',' '\n' | grep -Fxq 'upstream_version'; then
	bad "candidate input parser: upstream_version input was not detected ($cand_bad_inputs)"
	cand_fixture_bad=1
fi
if [ "$cand_fixture_bad" = 0 ]; then
	ok "candidate trigger/input parser: other events and manual upstream inputs fail the exact contract"
fi
cand_detect="$(extract_job_step_full verify "Use fixed precheck upstream snapshot" "$CW")"
precheck_step="$(extract_job_step_full precheck "Precheck pipeline mode and upstream state" "$CW")"
if printf '%s\n' "$cand_detect" | grep -Fq 'PRECHECK_TAG: ${{ needs.precheck.outputs.upstream_tag }}' &&
	printf '%s\n' "$cand_detect" | grep -Fq 'PRECHECK_COMMIT: ${{ needs.precheck.outputs.upstream_commit }}' &&
	! printf '%s\n' "$cand_detect" | grep -Fq 'detect-upstream.sh' &&
	printf '%s\n' "$precheck_step" | grep -Fq 'GH_TOKEN: ${{ secrets.GITHUB_TOKEN }}' &&
	grep -Fq './scripts/detect-upstream.sh' "$ROOT/scripts/pipeline-precheck.sh"; then
	ok "candidate workflow: single authenticated detect-upstream snapshot resolved in precheck and reused by verify"
else
	bad "candidate workflow: upstream selection is not a single authenticated precheck snapshot"
fi
if grep -Fq 'draft' "$ROOT/scripts/detect-upstream.sh" &&
	grep -Fq 'prerelease' "$ROOT/scripts/detect-upstream.sh" &&
	grep -Fq 'published_at' "$ROOT/scripts/detect-upstream.sh"; then
	ok "upstream selection: GitHub Release publication state fields are enforced"
else
	bad "upstream selection: GitHub Release publication state check missing"
fi
cand_bad="$(printf '%s\n' "$cand_block" | grep -En ':latest|update-latest|retag-formal|publish-release|FORMAL_TAG|release-promotion|git tag ' || true)"
if [ -z "$cand_bad" ]; then
	ok "candidate workflow: never writes formal OCI/Git tags, latest or approval Environment"
else
	bad "candidate workflow: formal release channel reference present: $cand_bad"
fi
cand_pub="$(extract_job_run candidate "Publish candidate image and record identity" "$CW")"
if printf '%s\n' "$cand_pub" | grep -Fq -- '--tag "${IMAGE_NAME}:${CANDIDATE_TAG}"' &&
	[ "$(printf '%s\n' "$cand_pub" | grep -Fc -- '--tag ')" = "1" ] &&
	! printf '%s\n' "$cand_pub" | grep -q ':latest'; then
	ok "candidate workflow: publishes only the immutable candidate OCI tag"
else
	bad "candidate workflow: candidate publish can write unexpected tags"
fi
cand_build="$(extract_job_run candidate "Build local candidate image" "$CW")"
if printf '%s\n' "$cand_build" | grep -Fq -- '-t "${IMAGE_NAME}:${CANDIDATE_TAG}"' &&
	! printf '%s\n' "$cand_build" | grep -q ':latest'; then
	ok "candidate workflow: local candidate image tagged only as candidate"
else
	bad "candidate workflow: local build can tag latest or formal channel"
fi
cand_release="$(extract_job_run candidate "Create candidate Pre-release with verified assets" "$CW")"
if printf '%s\n' "$cand_release" | grep -Fq 'gh release create "$CANDIDATE_TAG"' &&
	printf '%s\n' "$cand_release" | grep -Fq -- '--prerelease' &&
	printf '%s\n' "$cand_release" | grep -Fq -- '--target "$PROJECT_SHA"'; then
	ok "candidate workflow: creates only a Candidate Pre-release at the project commit"
else
	bad "candidate workflow: Candidate Pre-release contract incomplete"
fi
if [ "$(top_perms "$CW")" = "contents: read" ] &&
	[ "$(job_perms candidate "$CW")" = "contents: write;packages: write;" ]; then
	ok "candidate workflow: write permissions limited to candidate job"
else
	bad "candidate workflow: permission boundary incomplete"
fi
# --- Promote workflow triggers, permissions and Environment ---
prom_on="$(awk '/^on:/{p=1;next} p && /^permissions:/{exit} p' "$PW")"
prom_dispatch="$(printf '%s\n' "$prom_on" | awk '/^  workflow_dispatch:/{p=1;next} p && /^  [^[:space:]]/{exit} p')"
prepare_block="$(job_block prepare "$PW")"
release_block="$(job_block release "$PW")"
if printf '%s\n' "$prom_dispatch" | grep -Fq 'mode:' &&
	printf '%s\n' "$prom_dispatch" | grep -Fq 'candidate_version:' &&
	printf '%s\n' "$prom_dispatch" | grep -Fq 'promote' &&
	printf '%s\n' "$prom_dispatch" | grep -Fq 'recover' &&
	! printf '%s\n' "$prom_dispatch" | grep -Eq 'upstream_(version|tag|commit)' &&
	printf '%s\n' "$release_block" | grep -Fq "needs.precheck.outputs.mode == 'promote' || needs.precheck.outputs.mode == 'recover'" &&
	printf '%s\n' "$prepare_block" | grep -Fq "needs.precheck.outputs.mode == 'promote' || needs.precheck.outputs.mode == 'recover'"; then
	ok "promote workflow: manual promote/recover inputs only, no upstream selection input"
else
	bad "promote workflow: dispatch inputs or job gates allow implicit promote/recover"
fi
if [ "$(top_perms "$PW")" = "contents: read" ] &&
	[ "$(job_perms prepare "$PW")" = "contents: read;packages: read;" ] &&
	[ "$(job_perms release "$PW")" = "actions: read;contents: write;packages: write;" ] &&
	printf '%s\n' "$release_block" | grep -q '^    environment: release-promotion$' &&
	! printf '%s\n' "$prepare_block" | grep -q '^    environment:'; then
	ok "promote workflow: prepare is read-only and formal writes require release-promotion Environment"
else
	bad "promote workflow: permissions or release-promotion Environment boundary incomplete"
fi
# --- Promote reuses the verified candidate digest without rebuilding ---
prom_rebuild="$(printf '%s\n' "$prepare_block" "$release_block" | grep -En '(^|[[:space:]])docker[[:space:]]+build([[:space:]]|$)|(^|[[:space:]])buildx[[:space:]]+build([[:space:]]|$)|Dockerfile' || true)"
if [ -z "$prom_rebuild" ]; then
	ok "promote workflow: never rebuilds a candidate image"
else
	bad "promote workflow: image build command present: $prom_rebuild"
fi
prepare_verify="$(extract_job_run prepare "Verify candidate record and asset bundle" "$PW")"
if printf '%s\n' "$prepare_verify" | grep -Fq 'verify-bundle' &&
	printf '%s\n' "$prepare_verify" | grep -Fq '"$RUNNER_TEMP/candidaterecord" verify' &&
	printf '%s\n' "$prepare_verify" | grep -Fq '"record_valid":true,"assets_verified":true'; then
	ok "promote prepare: verifies candidate record, manifest, binary and identity bundle"
else
	bad "promote prepare: candidate identity/evidence verification incomplete"
fi
prepare_remote="$(extract_job_run prepare "Verify remote candidate image identity" "$PW")"
if printf '%s\n' "$prepare_remote" | grep -Fq 'verify-raw-manifest' &&
	printf '%s\n' "$prepare_remote" | grep -Fq -- '-expected-digest "$IMAGE_DIGEST"' &&
	printf '%s\n' "$prepare_remote" | grep -Fq 'verify-local' &&
	printf '%s\n' "$prepare_remote" | grep -Fq 'docker pull --platform linux/amd64 "$IMAGE_REF"'; then
	ok "promote prepare: re-verifies remote candidate digest and image identity"
else
	bad "promote prepare: remote candidate digest/identity verification incomplete"
fi
prom_retag="$(extract_job_run release "Apply or verify formal OCI tag at exact candidate digest" "$PW")"
if printf '%s\n' "$prom_retag" | grep -Fq 'retag-formal' &&
	printf '%s\n' "$prom_retag" | grep -Fq -- '-source "$IMAGE_REF"' &&
	printf '%s\n' "$prom_retag" | grep -Fq -- '-target "$FORMAL_IMAGE_REF"' &&
	printf '%s\n' "$prom_retag" | grep -Fq -- '-digest "$IMAGE_DIGEST"' &&
	printf '%s\n' "$prom_retag" | grep -Fq -- '-expected-digest "$IMAGE_DIGEST"'; then
	ok "promote release: formal tag is set at the exact verified candidate digest"
else
	bad "promote release: formal tag digest contract incomplete"
fi
prom_latest="$(extract_job_run release "Update latest OCI tag" "$PW")"
if printf '%s\n' "$prom_latest" | grep -Fq 'update-latest' &&
	printf '%s\n' "$prom_latest" | grep -Fq -- '-source "$IMAGE_REF"' &&
	printf '%s\n' "$prom_latest" | grep -Fq -- '-latest "$LATEST_IMAGE_REF"' &&
	printf '%s\n' "$prom_latest" | grep -Fq -- '-digest "$IMAGE_DIGEST"'; then
	ok "promote release: latest tag must reuse the exact candidate digest"
else
	bad "promote release: latest tag digest contract incomplete"
fi

# --- Promote step order and no writes before verification ---
order_ok=1
prev=0
while IFS= read -r name; do
	[ -n "$name" ] || continue
	line="$(awk -v want="$name" '
		/^  release:$/ { inrel=1; next }
		inrel && /^  [^[:space:]]/ { exit }
		inrel && /^      - name: / { sub(/^      - name: /, "", $0); if ($0==want) { print NR; exit } }
	' "$PW")"
	if [ -z "$line" ] || [ "$line" -le "$prev" ]; then
		order_ok=0
	fi
	prev="${line:-$prev}"
done <<'ORDER'
Validate workflow inputs
Require GitHub CLI immutable verification commands
Download candidate assets and verify no drift
Verify candidate commit is in main history
Inspect existing formal Release state
Apply or verify formal OCI tag at exact candidate digest
Verify or create formal Git project tag
Prepare formal Release assets
Create formal Draft Release
Upload missing Draft Release assets
Download and validate final formal Release assets
Publish formal Release
Verify Immutable Release and assets
Re-verify Git project tag and record post-release audit
Update latest OCI tag
ORDER
if [ "$order_ok" = 1 ]; then
	ok "promote order: verify -> formal tag -> draft -> publish -> immutable verify -> git tag audit -> latest"
else
	bad "promote order: release verification/order contract incomplete"
fi
verify_step="$(extract_job_run release "Download candidate assets and verify no drift" "$PW")"
immutable_step="$(extract_job_run release "Verify Immutable Release and assets" "$PW")"
if printf '%s\n' "$verify_step" | grep -Fq 'verify-bundle' &&
	printf '%s\n' "$verify_step" | grep -Fq '"$RUNNER_TEMP/candidaterecord" verify' &&
	printf '%s\n' "$verify_step" | grep -Fq 'candidate assets drifted after prepare verification' &&
	printf '%s\n' "$immutable_step" | grep -Fq 'gh release verify "$FORMAL_TAG"' &&
	printf '%s\n' "$immutable_step" | grep -Fq 'gh release verify-asset "$FORMAL_TAG"'; then
	ok "promote release: asset drift check and immutable verification gate publishing"
else
	bad "promote release: drift/immutable verification contract incomplete"
fi
ancestry_step="$(extract_job_run release "Verify candidate commit is in main history" "$PW")"
if printf '%s\n' "$prepare_verify" | grep -Fq 'normalize_project_repo()' &&
	printf '%s\n' "$prepare_verify" | grep -Fq 'EXPECTED_IMAGE_REPO="ghcr.io/${WORKFLOW_REPOSITORY_NORM}"' &&
	printf '%s\n' "$prepare_verify" | grep -Fq 'candidate image repository does not match project repository' &&
	printf '%s\n' "$verify_step" | grep -Fq 'normalize_project_repo()' &&
	printf '%s\n' "$verify_step" | grep -Fq 'EXPECTED_IMAGE_REPO="ghcr.io/${WORKFLOW_REPOSITORY_NORM}"' &&
	printf '%s\n' "$verify_step" | grep -Fq 'PROJECT_REPOSITORY=${RECORD_PROJECT_REPOSITORY_NORM}' &&
	printf '%s\n' "$verify_step" | grep -Fq 'candidate image repository does not match project repository' &&
	[ "$(printf '%s\n' "$prepare_verify" | grep -Fc 'EXPECTED_IMAGE_REPO=')" = 1 ] &&
	[ "$(printf '%s\n' "$verify_step" | grep -Fc 'EXPECTED_IMAGE_REPO=')" = 1 ]; then
	ok "promote workflow: prepare and release independently bind image repository to project repository"
else
	bad "promote workflow: independent image/project repository binding incomplete"
fi
if printf '%s\n' "$ancestry_step" | grep -Fq 'git merge-base --is-ancestor "$COMMIT" "$MAIN_REF"' &&
	printf '%s\n' "$ancestry_step" | grep -Fq 'refs/remotes/origin/main' &&
	printf '%s\n' "$ancestry_step" | grep -Fq 'git rev-parse --is-shallow-repository' &&
	printf '%s\n' "$ancestry_step" | grep -Fq 'git fetch --no-tags --unshallow origin' &&
	printf '%s\n' "$ancestry_step" | grep -Fq 'git cat-file -e "${COMMIT}^{commit}"' &&
	printf '%s\n' "$ancestry_step" | grep -Fq 'git ls-remote origin refs/heads/main' &&
	! printf '%s\n' "$ancestry_step" | grep -Eq 'git[[:space:]]+(push|tag|cherry-pick|reset|rebase)([[:space:]]|$)|git[[:space:]]+merge[[:space:]]'; then
	ok "promote release: main-ancestry gate reads remote main history and performs no Git writes"
else
	bad "promote release: main-ancestry gate contract incomplete"
fi
early_writes="$(awk '
	/^  release:$/ { inrel=1; next }
	inrel && /^  [^[:space:]]/ { exit }
	inrel && /^      - name: Log in to GHCR/ { exit }
	inrel && /--method[[:space:]]+(POST|PATCH)|gh release (create|upload|edit)|retag-formal|update-latest|docker push/ { print NR ":" $0 }
' "$PW")"
if [ -z "$early_writes" ]; then
	ok "promote release: no formal write occurs before candidate verification"
else
	bad "promote release: formal write before verification: $early_writes"
fi
prepare_writes="$(printf '%s\n' "$prepare_block" | grep -En -- '--method[[:space:]]+(POST|PATCH)|gh release (create|upload|edit)|retag-formal|update-latest|docker push' || true)"
if [ -z "$prepare_writes" ]; then
	ok "promote prepare: read-only (no formal writes)"
else
	bad "promote prepare: write command present: $prepare_writes"
fi
mode_condition="$(grep -En '^[[:space:]]*if:.*(MODE|inputs\.mode)' "$PW" || true)"
if [ -z "$mode_condition" ]; then
	ok "promote flow: recover cannot skip verification steps conditionally"
else
	bad "promote flow: verification step can be skipped by mode condition: $mode_condition"
fi
if grep -Fq 'merge-recover-release-draft-assets' "$PW" &&
	grep -Fq 'validate-recover-release-assets' "$PW" &&
	grep -Fq 'write-release-assets' "$PW" &&
	grep -Fq 'write-pre-release-git-tag-audit' "$PW" &&
	grep -Fq 'write-post-release-git-tag-audit' "$PW"; then
	ok "promote flow: recover uses the same verified record/digest/evidence chain"
else
	bad "promote flow: recover evidence/verification command set incomplete"
fi
if grep -q 'TestRecoverReleasePreReleaseDraftAssetsReusesOriginalAuditRunID' "$ROOT/scripts/candidaterecord/release_assets_test.go" &&
	grep -q 'TestFormalImageTagRetagExactDigest' "$ROOT/scripts/candidaterecord/retag_test.go" &&
	grep -q 'TestLatestImageTagExactDigestUpdate' "$ROOT/scripts/candidaterecord/retag_test.go"; then
	ok "candidaterecord tests: recover asset merge, exact-digest retag and latest update covered"
else
	bad "candidaterecord tests: recover/retag/latest coverage missing"
fi
# --- Input validation behavior (extracted release workflow step) ---
TIN="$TMP/inputtest"
mkdir -p "$TIN/scripts"
cp "$ROOT/scripts/project-version.sh" "$TIN/scripts/"
printf '0.1.0' > "$TIN/VERSION"
extract_job_run release "Validate workflow inputs" "$PW" > "$TIN/validate.sh"
validate_once() {
	: > "$TIN/env"
	(cd "$TIN" && MODE_INPUT="$1" CANDIDATE_VERSION_INPUT="$2" \
		GITHUB_ENV="$TIN/env" GITHUB_SERVER_URL="https://github.com" GITHUB_REPOSITORY="example/repo" \
		sh validate.sh) >/dev/null 2>"$TIN/err"
}
if validate_once promote 0.1.0-rc.1 &&
	grep -q '^MODE=promote$' "$TIN/env" &&
	grep -q '^CANDIDATE_TAG=v0.1.0-rc.1$' "$TIN/env" &&
	grep -q '^FORMAL_TAG=v0.1.0$' "$TIN/env"; then
	ok "input validation: promote inputs resolve candidate and formal tags"
else
	bad "input validation: valid promote inputs rejected: $(cat "$TIN/err")"
fi
if validate_once recover 0.1.0-rc.2 && grep -q '^MODE=recover$' "$TIN/env"; then
	ok "input validation: recover mode accepted"
else
	bad "input validation: valid recover inputs rejected"
fi
validate_bad_ok=1
for pair in "publish 0.1.0-rc.1" "promote 0.1.0" "promote 0.1.0-rc.0" "promote 0.1.0-rc.01" "promote 0.1.0-rc.x" "promote 0.1.1-rc.1" "recover 0.1.0-rc."; do
	m="${pair%% *}"
	v="${pair#* }"
	if validate_once "$m" "$v"; then
		bad "input validation: invalid inputs accepted: mode=$m candidate_version=$v"
		validate_bad_ok=0
	fi
done
[ "$validate_bad_ok" = 1 ] && ok "input validation: invalid mode/version inputs fail closed"
# --- Git project tag verification behavior (fail-closed on mismatch) ---
TAGDIR="$TMP/tagtest"
mkdir -p "$TAGDIR/bin" "$TAGDIR/runner" "$TAGDIR/candidate" "$TAGDIR/state"
extract_job_run release "Verify or create formal Git project tag" "$PW" > "$TAGDIR/step.sh"
cat > "$TAGDIR/bin/git" <<'TAG_GIT'
#!/bin/sh
set -eu
[ "${1:-}" = "ls-remote" ] || exit 1
if [ -f "$FAKE_STATE/created" ]; then
	printf '%s\trefs/tags/%s\n' "$PROJECT_COMMIT" "$FORMAL_TAG"
else
	printf '%s' "${FAKE_TAGS:-}"
fi
TAG_GIT
cat > "$TAGDIR/bin/gh" <<'TAG_GH'
#!/bin/sh
set -eu
printf 'gh %s\n' "$*" >> "$FAKE_STATE/gh.log"
[ "${1:-}" = "api" ] || exit 1
case " $* " in
	*" --method POST "*) ;;
	*) exit 1 ;;
esac
if [ "${FAKE_GH_CREATE_FAIL:-0}" = 1 ]; then exit 1; fi
: > "$FAKE_STATE/created"
TAG_GH
cat > "$TAGDIR/runner/candidaterecord" <<'TAG_REC'
#!/bin/sh
printf 'candidaterecord %s\n' "$*" >> "$FAKE_STATE/record.log"
out=""
while [ $# -gt 0 ]; do
	case "$1" in
		-out) out="$2"; shift 2 ;;
		*) shift ;;
	esac
done
[ -z "$out" ] || printf '{}\n' > "$out"
TAG_REC
chmod +x "$TAGDIR/bin/git" "$TAGDIR/bin/gh" "$TAGDIR/runner/candidaterecord"
TAG_A="$(printf '%040s' '' | tr ' ' a)"
TAG_B="$(printf '%040s' '' | tr ' ' b)"
tag_direct="$(printf '%s\trefs/tags/v0.1.0\n' "$TAG_A")"
tag_mismatch="$(printf '%s\trefs/tags/v0.1.0\n' "$TAG_B")"
tag_annotated="$(printf '%s\trefs/tags/v0.1.0^{}\n' "$TAG_A")"
tag_prefer_peeled="$(printf '%s\trefs/tags/v0.1.0^{}\n%s\trefs/tags/v0.1.0\n' "$TAG_A" "$TAG_B")"
tag_run() {
	state="$1"; tags="$2"; create_fail="${3:-0}"
	rm -rf "$TAGDIR/state"
	mkdir -p "$TAGDIR/state"
	: > "$TAGDIR/state/gh.log"
	: > "$TAGDIR/state/record.log"
	(cd "$TAGDIR" && PATH="$TAGDIR/bin:$PATH" GITHUB_REPOSITORY=example/repo \
		FORMAL_TAG=v0.1.0 PROJECT_COMMIT="$TAG_A" RELEASE_STATE="$state" \
		CANDIDATE_DIR="$TAGDIR/candidate" GITHUB_RUN_ID=99 RUNNER_TEMP="$TAGDIR/runner" \
		FAKE_STATE="$TAGDIR/state" FAKE_TAGS="$tags" FAKE_GH_CREATE_FAIL="$create_fail" \
		sh step.sh) >/dev/null 2>"$TAGDIR/err"
}
if tag_run draft "$tag_mismatch"; then
	bad "promote tag gate: git project tag pointing to another commit accepted"
else
	if [ ! -s "$TAGDIR/state/gh.log" ] && [ ! -s "$TAGDIR/state/record.log" ]; then
		ok "promote tag gate: mismatched Git project tag fails closed without writes"
	else
		bad "promote tag gate: mismatched tag produced writes"
	fi
fi
if tag_run draft "$tag_direct" &&
	grep -q 'write-pre-release-git-tag-audit' "$TAGDIR/state/record.log" &&
	[ ! -s "$TAGDIR/state/gh.log" ]; then
	ok "promote tag gate: matching lightweight tag is reused and audited"
else
	bad "promote tag gate: matching lightweight tag failed: $(cat "$TAGDIR/err")"
fi
if tag_run draft "$tag_prefer_peeled" &&
	grep -q 'write-pre-release-git-tag-audit' "$TAGDIR/state/record.log"; then
	ok "promote tag gate: annotated tag peels to candidate commit"
else
	bad "promote tag gate: annotated peeled tag failed: $(cat "$TAGDIR/err")"
fi
if tag_run draft "$tag_annotated"; then
	ok "promote tag gate: peeled-only annotated tag accepted"
else
	bad "promote tag gate: peeled-only annotated tag failed: $(cat "$TAGDIR/err")"
fi
if tag_run published ""; then
	bad "promote tag gate: published Release with missing Git tag accepted"
else
	if [ ! -s "$TAGDIR/state/gh.log" ] && [ ! -s "$TAGDIR/state/record.log" ]; then
		ok "promote tag gate: published Release with missing Git tag fails closed"
	else
		bad "promote tag gate: missing tag for published Release produced writes"
	fi
fi
if tag_run published "$tag_direct" &&
	[ ! -s "$TAGDIR/state/gh.log" ] && [ ! -s "$TAGDIR/state/record.log" ]; then
	ok "promote tag gate: published Release reuses matching tag without audit rewrite"
else
	bad "promote tag gate: published Release matching tag failed: $(cat "$TAGDIR/err")"
fi
if tag_run absent "" &&
	grep -q -- '--method POST' "$TAGDIR/state/gh.log" &&
	grep -q 'write-pre-release-git-tag-audit' "$TAGDIR/state/record.log"; then
	ok "promote tag gate: missing tag created at candidate commit then audited"
else
	bad "promote tag gate: tag create path failed: $(cat "$TAGDIR/err")"
fi
if tag_run absent "" 1; then
	bad "promote tag gate: failed create attempt did not fail closed"
else
	ok "promote tag gate: failed create attempt re-query fails closed"
fi
# --- Promote main-ancestry gate behavior (isolated fake git/gh/docker) ---
ANCDIR="$TMP/ancestrytest"
mkdir -p "$ANCDIR/bin" "$ANCDIR/runner" "$ANCDIR/state"
extract_job_run release "Verify candidate commit is in main history" "$PW" > "$ANCDIR/step.sh"
cat > "$ANCDIR/bin/git" <<'ANC_GIT'
#!/bin/sh
set -eu
printf 'git %s\n' "$*" >> "$FAKE_STATE/git.log"
cmd="${1:-}"
case "$cmd" in
	rev-parse)
		case " $* " in
			*" --is-shallow-repository "*)
				if [ -f "$FAKE_STATE/fetched" ]; then printf '%s\n' "${FAKE_POST_SHALLOW:-false}"; else printf '%s\n' "${FAKE_SHALLOW:-false}"; fi
				exit 0 ;;
			*" --verify "*)
				last=""
				for arg in "$@"; do last="$arg"; done
				case "$last" in
					refs/remotes/origin/main*)
						[ "${FAKE_MAIN_MISSING:-0}" = 0 ] || exit 1
						printf '%s\n' "${FAKE_MAIN_COMMIT:-$FAKE_PROJECT_COMMIT}" ;;
					*)
						[ "${FAKE_COMMIT_EXISTS:-1}" = 1 ] || exit 1
						base="${last%%\{*}"
						base="${base%\^}"
						if [ "${FAKE_RESOLVED_MISMATCH:-0}" = 1 ]; then printf '%s\n' "$FAKE_RESOLVED_COMMIT"; else printf '%s\n' "$base"; fi ;;
				esac
				exit 0 ;;
			*) exit 1 ;;
		esac ;;
	fetch)
		[ "${FAKE_FETCH_RC:-0}" = 0 ] || exit "$FAKE_FETCH_RC"
		: > "$FAKE_STATE/fetched"
		exit 0 ;;
	ls-remote)
		[ "${FAKE_LS_RC:-0}" = 0 ] || exit "$FAKE_LS_RC"
		printf '%s\trefs/heads/main\n' "${FAKE_REMOTE_HEAD:-$FAKE_MAIN_COMMIT}"
		exit 0 ;;
	cat-file)
		[ "${FAKE_CATFILE_RC:-0}" = 0 ] || exit "$FAKE_CATFILE_RC"
		exit 0 ;;
	merge-base)
		printf 'merge-base %s\n' "$*" >> "$FAKE_STATE/merge-base.log"
		exit "${FAKE_ANCESTRY_RC:-0}" ;;
	*) exit 1 ;;
esac
ANC_GIT
for tool in gh docker; do
	cat > "$ANCDIR/bin/$tool" <<'ANC_TOOL'
#!/bin/sh
printf '%s %s\n' "${0##*/}" "$*" >> "$FAKE_STATE/${0##*/}.log"
exit 0
ANC_TOOL
done
cat > "$ANCDIR/runner/candidaterecord" <<'ANC_REC'
#!/bin/sh
printf 'candidaterecord %s\n' "$*" >> "$FAKE_STATE/candidaterecord.log"
exit 0
ANC_REC
chmod +x "$ANCDIR/bin/git" "$ANCDIR/bin/gh" "$ANCDIR/bin/docker" "$ANCDIR/runner/candidaterecord"
ANC_A="$(printf '%040s' '' | tr ' ' a)"
ANC_B="$(printf '%040s' '' | tr ' ' b)"
anc_reset() {
	rm -rf "$ANCDIR/state"
	mkdir -p "$ANCDIR/state"
	: > "$ANCDIR/state/git.log"
	: > "$ANCDIR/state/gh.log"
	: > "$ANCDIR/state/docker.log"
	: > "$ANCDIR/state/candidaterecord.log"
	: > "$ANCDIR/state/merge-base.log"
}
anc_run() {
	rm -f "$ANCDIR/state/fetched"
	( cd "$ANCDIR" && env \
		PATH="$ANCDIR/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin" \
		FAKE_STATE="$ANCDIR/state" \
		GITHUB_REPOSITORY="example/repo" \
		PROJECT_REPOSITORY="${PROJECT_REPOSITORY:-example/repo}" \
		PROJECT_COMMIT="${PROJECT_COMMIT:-$ANC_A}" \
		FAKE_PROJECT_COMMIT="${FAKE_PROJECT_COMMIT:-$ANC_A}" \
		FAKE_MAIN_COMMIT="${FAKE_MAIN_COMMIT:-$ANC_A}" \
		FAKE_REMOTE_HEAD="${FAKE_REMOTE_HEAD:-}" \
		FAKE_SHALLOW="${FAKE_SHALLOW:-false}" \
		FAKE_POST_SHALLOW="${FAKE_POST_SHALLOW:-false}" \
		FAKE_FETCH_RC="${FAKE_FETCH_RC:-0}" \
		FAKE_LS_RC="${FAKE_LS_RC:-0}" \
		FAKE_MAIN_MISSING="${FAKE_MAIN_MISSING:-0}" \
		FAKE_COMMIT_EXISTS="${FAKE_COMMIT_EXISTS:-1}" \
		FAKE_CATFILE_RC="${FAKE_CATFILE_RC:-0}" \
		FAKE_RESOLVED_MISMATCH="${FAKE_RESOLVED_MISMATCH:-0}" \
		FAKE_RESOLVED_COMMIT="${FAKE_RESOLVED_COMMIT:-$ANC_B}" \
		FAKE_ANCESTRY_RC="${FAKE_ANCESTRY_RC:-0}" \
		RUNNER_TEMP="$ANCDIR/runner" \
		sh step.sh ) >/dev/null 2>"$ANCDIR/err"
}
anc_no_writes() {
	if [ -s "$ANCDIR/state/gh.log" ] || [ -s "$ANCDIR/state/docker.log" ] || [ -s "$ANCDIR/state/candidaterecord.log" ]; then return 1; fi
	if grep -Eq 'git[[:space:]]+(push|tag|cherry-pick|reset|rebase)([[:space:]]|$)|git[[:space:]]+merge[[:space:]]' "$ANCDIR/state/git.log"; then return 1; fi
	return 0
}
anc_reset
if ( FAKE_SHALLOW=true anc_run ) &&
	grep -Fq 'git fetch --no-tags --unshallow origin +refs/heads/main:refs/remotes/origin/main' "$ANCDIR/state/git.log" &&
	grep -Fq "merge-base --is-ancestor $ANC_A refs/remotes/origin/main" "$ANCDIR/state/merge-base.log" &&
	anc_no_writes; then
	ok "promote ancestry: shallow checkout unshallows main and accepts an ancestor commit"
else
	bad "promote ancestry: valid shallow history rejected: $(cat "$ANCDIR/err")"
fi
anc_reset
if anc_run &&
	grep -Fq 'git fetch --no-tags origin +refs/heads/main:refs/remotes/origin/main' "$ANCDIR/state/git.log" &&
	! grep -Fq -- '--unshallow' "$ANCDIR/state/git.log" &&
	anc_no_writes; then
	ok "promote ancestry: non-shallow checkout refreshes main and accepts an ancestor commit"
else
	bad "promote ancestry: valid complete history rejected: $(cat "$ANCDIR/err")"
fi
anc_fail_case() {
	case "$1" in
		malformed-commit) PROJECT_COMMIT="not-a-commit" ;;
		missing-commit) FAKE_COMMIT_EXISTS=0 ;;
		missing-object) FAKE_CATFILE_RC=1 ;;
		not-ancestor) PROJECT_COMMIT="$ANC_B"; FAKE_MAIN_COMMIT="$ANC_A"; FAKE_ANCESTRY_RC=1 ;;
		merge-base-error) FAKE_ANCESTRY_RC=2 ;;
		fetch-failure) FAKE_SHALLOW=true; FAKE_FETCH_RC=1 ;;
		still-shallow) FAKE_SHALLOW=true; FAKE_POST_SHALLOW=true ;;
		missing-main) FAKE_MAIN_MISSING=1 ;;
		remote-main-mismatch) FAKE_REMOTE_HEAD="$ANC_B" ;;
		ls-remote-failure) FAKE_LS_RC=1 ;;
		repository-mismatch) PROJECT_REPOSITORY="other/repo" ;;
		esac
	anc_run
}
for anc_label in malformed-commit missing-commit missing-object not-ancestor merge-base-error fetch-failure still-shallow missing-main remote-main-mismatch ls-remote-failure repository-mismatch; do
	anc_reset
	if ( anc_fail_case "$anc_label" ); then
		bad "promote ancestry: $anc_label was accepted"
	else
		anc_case_ok=1
		anc_no_writes || anc_case_ok=0
		case "$anc_label" in
			not-ancestor)
				grep -Fq "merge-base --is-ancestor $ANC_B refs/remotes/origin/main" "$ANCDIR/state/merge-base.log" || anc_case_ok=0 ;;
			merge-base-error)
				grep -Fq "merge-base --is-ancestor $ANC_A refs/remotes/origin/main" "$ANCDIR/state/merge-base.log" || anc_case_ok=0 ;;
			*)
				[ ! -s "$ANCDIR/state/merge-base.log" ] || anc_case_ok=0 ;;
			esac
		if [ "$anc_case_ok" = 1 ]; then
			ok "promote ancestry: $anc_label fails closed before publish calls"
		else
			bad "promote ancestry: $anc_label failed without expected gate/state"
		fi
	fi
done
# --- Exact-digest retag and latest update command behavior ---
CMD_DIR="$TMP/cmdtest"
mkdir -p "$CMD_DIR/runner"
cat > "$CMD_DIR/runner/candidaterecord" <<'CMD_REC'
#!/bin/sh
printf 'candidaterecord %s\n' "$*" >> "$FAKE_STATE/record.log"
exit 0
CMD_REC
chmod +x "$CMD_DIR/runner/candidaterecord"
extract_job_run release "Apply or verify formal OCI tag at exact candidate digest" "$PW" > "$CMD_DIR/retag.sh"
extract_job_run release "Update latest OCI tag" "$PW" > "$CMD_DIR/latest.sh"
DIG="$(printf '%064s' '' | tr ' ' c)"
rm -f "$CMD_DIR/record.log"
if (cd "$CMD_DIR" && RUNNER_TEMP="$CMD_DIR/runner" FAKE_STATE="$CMD_DIR" \
	RELEASE_STATE=draft IMAGE_REF="ghcr.io/example/repo@sha256:$DIG" \
	FORMAL_IMAGE_REF="ghcr.io/example/repo:v0.1.0" IMAGE_DIGEST="sha256:$DIG" \
	IMAGE_MEDIA_TYPE="application/vnd.oci.image.manifest.v1+json" \
	sh retag.sh) >/dev/null 2>"$CMD_DIR/err"; then
	if grep -q "retag-formal -source ghcr.io/example/repo@sha256:$DIG -target ghcr.io/example/repo:v0.1.0 -digest sha256:$DIG" "$CMD_DIR/record.log"; then
		ok "retag step: formal tag is retagged from the exact candidate digest"
	else
		bad "retag step: retag arguments mismatch: $(cat "$CMD_DIR/record.log" 2>/dev/null)"
	fi
else
	bad "retag step: draft retag path failed: $(cat "$CMD_DIR/err")"
fi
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

# --- No other job can bypass Promote to formal channels ---
# publish-latest may write :latest tags after tests + AI gate, but it must
# never write formal OCI/Git tags, create a Release, or use the approval
# Environment. verify/test/candidate jobs must not touch latest/formal paths.
bypass_ok=1
for wf in "$ROOT"/.github/workflows/*.yml; do
	base="${wf##*/}"
	case "$base" in
		release-image.yml) continue ;;
		pipeline.yml) ;;
		*) bad "workflow isolation: unexpected active workflow $base"; bypass_ok=0; continue ;;
	esac
	for job in verify ai-gate publish candidate prepare; do
		block="$(job_block "$job" "$wf")"
		if printf '%s\n' "$block" | grep -Eq ':latest|update-latest|retag-formal|publish-release|release-promotion|FORMAL_TAG'; then
			bad "workflow isolation: pipeline job $job can reach formal/latest channels"
			bypass_ok=0
		fi
	done
	latest_block="$(job_block publish-latest "$wf")"
	if printf '%s\n' "$latest_block" | grep -Eq 'retag-formal|publish-release|release-promotion|FORMAL_TAG|gh release create|git tag |git push' ||
		printf '%s\n' "$latest_block" | grep -q '^    environment:'; then
		bad "workflow isolation: publish-latest can write formal release objects or uses approval Environment"
		bypass_ok=0
	fi
	if ! printf '%s\n' "$latest_block" | grep -q '^      packages: write$'; then
		bad "workflow isolation: publish-latest is missing packages write permission"
		bypass_ok=0
	fi
	release_block2="$(job_block release "$wf")"
	if ! printf '%s\n' "$release_block2" | grep -q '^    environment: release-promotion$'; then
		bad "workflow isolation: release job is missing release-promotion Environment"
		bypass_ok=0
	fi
	if grep -q 'gh release create' "$wf" && ! grep -q -- '--prerelease' "$wf"; then
		bad "workflow isolation: $base can create non-prerelease Release"
		bypass_ok=0
	fi
done
[ "$bypass_ok" = 1 ] && ok "workflow isolation: only publish-latest updates latest; formal writes require release job Environment approval"
# --- Legacy release-image quarantine (remote disable is external P0-A evidence) ---
if [ -f "$LW" ]; then
	legacy_refs="$(grep -l 'release-image\|publish-release' "$TW" "$CW" "$PW" 2>/dev/null || true)"
	if [ -z "$legacy_refs" ]; then
		ok "legacy quarantine: new workflows never invoke release-image or publish-release"
	else
		bad "legacy quarantine: new workflow references legacy publish path: $legacy_refs"
	fi
	RFD="$ROOT/docs/review/release-system-freeze.md"
	if grep -Fq 'P0-A' "$RFD" && grep -Fq 'release-image.yml' "$RFD" &&
		grep -Eq '已禁用|远程.*禁用' "$RFD" && grep -Fq '保留' "$RFD" && grep -Fq '删除' "$RFD"; then
		ok "legacy quarantine: file retained locally, remote disable recorded as P0-A external evidence, deletion pending acceptance"
	else
		bad "legacy quarantine: documentation does not record remote disable/retain/deletion contract"
	fi
else
	ok "legacy quarantine: release-image.yml has been removed from the local tree"
fi
# --- Candidate behavior: order, fail-closed gates and conflict protection ---
# Kept in a separate script so each test file stays within the file-size gate.
if [ ! -f "$ROOT/scripts/test-ci-candidate-workflow.sh" ]; then
	bad "candidate behavior: test script missing"
elif sh "$ROOT/scripts/test-ci-candidate-workflow.sh"; then
	ok "candidate behavior: order, fail-closed gates and conflict tests passed"
else
	bad "candidate behavior: order, fail-closed gates and conflict tests failed"
fi
# --- Promote main-ancestry real-Git integration ---
if [ ! -f "$ROOT/scripts/test-ci-ancestry-git.sh" ]; then
	bad "ancestry integration: test script missing"
elif sh "$ROOT/scripts/test-ci-ancestry-git.sh"; then
	ok "ancestry integration: real-Git main-ancestry tests passed"
else
	bad "ancestry integration: real-Git main-ancestry tests failed"
fi
if [ "$fail" -ne 0 ]; then
	echo "CI release workflow contract tests: FAILED" >&2
	exit 1
fi
echo "CI release workflow contract tests: OK"
