#!/bin/sh
# Offline real-Git integration tests for the Promote main-ancestry gate.
# Extracts the actual workflow step and runs it against local repositories.
# No network, no GitHub, no GHCR and no remote writes are performed.
set -eu

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"
TMP="$(mktemp -d "${TMPDIR:-/tmp}/cfc-ancestry-git.XXXXXX")"
cleanup() { rm -rf "$TMP"; }
trap cleanup EXIT INT TERM

fail=0
ok() { printf 'ok - %s\n' "$1"; }
bad() { printf 'not ok - %s\n' "$1" >&2; fail=1; }

extract_job_run() {
	awk -v job="$1" -v want="$2" '
		/^jobs:/ { in_jobs=1; next }
		!in_jobs { next }
		$0 == "  " job ":" { injob=1; next }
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
	' "$3" | awk '
		$0 == "        run: |" { r=1; next }
		r && /^          / { sub(/^          /, "", $0); print; next }
		r && /^[[:space:]]*$/ { print; next }
	'
}

PW="$ROOT/.github/workflows/pipeline.yml"
STEP="$TMP/ancestry-step.sh"
extract_job_run release "Verify candidate commit is in main history" "$PW" > "$STEP"
if [ ! -s "$STEP" ]; then
	bad "ancestry integration: cannot extract workflow step"
else
	ok "ancestry integration: extracted real workflow step"
fi

REPO="$TMP/repo"
REMOTE="$TMP/remote.git"
WORK="$TMP/work"
SHALLOW="$TMP/shallow"
BROKEN="$TMP/broken"
git init -q --bare "$REMOTE"
git init -q "$REPO"
git -C "$REPO" config user.email test@example.invalid
git -C "$REPO" config user.name test
git -C "$REPO" config commit.gpgsign false
printf 'a\n' > "$REPO/file"
git -C "$REPO" add file
git -C "$REPO" commit -q -m base
A="$(git -C "$REPO" rev-parse HEAD)"
printf 'b\n' >> "$REPO/file"
git -C "$REPO" commit -qam candidate
B="$(git -C "$REPO" rev-parse HEAD)"
git -C "$REPO" branch -M main
git -C "$REPO" checkout -q -b feature
printf 'c\n' >> "$REPO/file"
git -C "$REPO" commit -qam feature
C="$(git -C "$REPO" rev-parse HEAD)"
git -C "$REPO" checkout -q main
printf 'd\n' >> "$REPO/file"
git -C "$REPO" commit -qam later
D="$(git -C "$REPO" rev-parse HEAD)"
git -C "$REPO" remote add origin "$REMOTE"
git -C "$REPO" push -q origin main feature
git -C "$REMOTE" symbolic-ref HEAD refs/heads/main
git clone -q "$REMOTE" "$WORK"
git clone -q --depth=1 "file://$REMOTE" "$SHALLOW"
git clone -q "$REMOTE" "$WORK-case"
# A local empty remote produces a real fetch failure without network access.
git init -q --bare "$TMP/empty.git"
git clone -q "$TMP/empty.git" "$BROKEN"

BIN="$TMP/bin"
STATE="$TMP/state"
RUNNER="$TMP/runner"
mkdir -p "$BIN" "$RUNNER"
for tool in gh docker candidaterecord; do
	cat > "$BIN/$tool" <<EOF
#!/bin/sh
printf '%s %s\\n' "$tool" "\$*" >> "$STATE/$tool.log"
exit 0
EOF
done
chmod +x "$BIN/gh" "$BIN/docker" "$BIN/candidaterecord"

remote_refs() {
	git -C "$REMOTE" for-each-ref --format='%(refname) %(objectname)' | sort
}
local_state() {
	git -C "$1" rev-parse HEAD
	git -C "$1" for-each-ref --format='%(refname) %(objectname)' refs/heads refs/tags | sort
}
run_step() {
	repo="$1"; commit="$2"; repo_name="${3-example/repo}"
	rm -rf "$STATE"
	mkdir -p "$STATE"
	(
		cd "$repo" && env \
			PATH="$BIN:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin" \
			RUNNER_TEMP="$RUNNER" \
			FAKE_STATE="$STATE" \
			GITHUB_REPOSITORY="example/repo" \
			PROJECT_REPOSITORY="$repo_name" \
			PROJECT_COMMIT="$commit" \
			sh "$STEP"
	) >/dev/null 2>"$TMP/err"
}

state_clean() {
	[ ! -s "$STATE/gh.log" ] && [ ! -s "$STATE/docker.log" ] && [ ! -s "$STATE/candidaterecord.log" ]
}

REMOTE_BEFORE="$(remote_refs)"
WORK_BEFORE="$(local_state "$WORK")"
if run_step "$WORK" "$B" && state_clean &&
	[ "$(git -C "$WORK" rev-parse refs/remotes/origin/main)" = "$D" ] &&
	[ "$(local_state "$WORK")" = "$WORK_BEFORE" ] &&
	[ "$(remote_refs)" = "$REMOTE_BEFORE" ]; then
	ok "ancestry integration: real full clone accepts main ancestor commit without remote writes"
else
	bad "ancestry integration: full clone ancestor case failed: $(cat "$TMP/err")"
fi

if ( run_step "$WORK-case" "$B" "Example/Repo" ) && state_clean &&
	[ "$(git -C "$WORK-case" rev-parse refs/remotes/origin/main)" = "$D" ]; then
	ok "ancestry integration: repository comparison normalizes full owner/repo case"
else
	bad "ancestry integration: case-normalized repository rejected: $(cat "$TMP/err")"
fi

if ! run_step "$WORK" "$C" && state_clean &&
	[ "$(local_state "$WORK")" = "$WORK_BEFORE" ]; then
	ok "ancestry integration: existing commit outside main history is rejected"
else
	bad "ancestry integration: non-ancestor commit was accepted or changed state"
fi

if ! run_step "$WORK" "$(printf '%040s' '' | tr ' ' 9)" && state_clean; then
	ok "ancestry integration: missing commit object fails closed"
else
	bad "ancestry integration: missing commit was accepted"
fi

if ! run_step "$WORK" "not-a-commit" && state_clean; then
	ok "ancestry integration: malformed commit fails closed"
else
	bad "ancestry integration: malformed commit was accepted"
fi

if ! run_step "$BROKEN" "$B" && state_clean; then
	ok "ancestry integration: unavailable remote main history fails closed"
else
	bad "ancestry integration: unavailable remote main history was accepted"
fi

if ! run_step "$WORK" "$B" "example/repo/extra" && state_clean; then
	ok "ancestry integration: malformed repository path fails closed"
else
	bad "ancestry integration: malformed repository path was accepted"
fi

SHALLOW_BEFORE="$(local_state "$SHALLOW")"
if [ "$(git -C "$SHALLOW" rev-parse --is-shallow-repository)" != "true" ]; then
	bad "ancestry integration: shallow fixture was not shallow"
elif run_step "$SHALLOW" "$B" && state_clean &&
	[ "$(git -C "$SHALLOW" rev-parse --is-shallow-repository)" = "false" ] &&
	[ "$(git -C "$SHALLOW" rev-parse refs/remotes/origin/main)" = "$D" ] &&
	[ "$(local_state "$SHALLOW")" = "$SHALLOW_BEFORE" ] &&
	[ "$(remote_refs)" = "$REMOTE_BEFORE" ]; then
	ok "ancestry integration: real shallow clone unshallows main and accepts an ancestor commit"
else
	bad "ancestry integration: shallow clone case failed: $(cat "$TMP/err")"
fi

if [ "$fail" -ne 0 ]; then
	echo "CI ancestry real-Git integration tests: FAILED" >&2
	exit 1
fi
echo "CI ancestry real-Git integration tests: OK"
