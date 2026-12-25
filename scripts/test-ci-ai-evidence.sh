#!/bin/sh
# Offline tests for project-change-summary.sh and ai-compat-evidence.sh.
set -eu
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"
TMP="$(mktemp -d "${TMPDIR:-/tmp}/cfc-ai-evidence.XXXXXX")"
cleanup() { rm -rf "$TMP"; }
trap cleanup EXIT INT TERM

fail=0
ok() { printf 'ok - %s\n' "$1"; }
bad() { printf 'not ok - %s\n' "$1" >&2; fail=1; }

mkdir -p "$TMP/bin" "$TMP/raw"
cat > "$TMP/bin/gh" <<'FAKE_GH'
#!/bin/sh
printf 'gh %s\n' "$*" >> "${FAKE_GH_LOG:-/dev/null}"
if [ "${FAKE_GH_FAIL:-0}" = "1" ]; then
	echo "api failure" >&2
	exit 1
fi
ref=""
for a in "$@"; do
	case "$a" in repos/*) ref="$a" ;; esac
done
case "$ref" in
	repos/cloudflare/cloudflared/compare/*) cat "${FAKE_UPSTREAM_COMPARE:?}" ;;
	repos/example/repo/compare/*) cat "${FAKE_PROJECT_COMPARE:?}" ;;
	repos/cloudflare/cloudflared/contents/*)
		path="${ref#repos/cloudflare/cloudflared/contents/}"
		path="${path%%\?*}"
		[ -f "${FAKE_RAW_DIR:?}/$path" ] || {
			echo "missing raw file: $path" >&2
			exit 1
		}
		cat "${FAKE_RAW_DIR:?}/$path"
		;;
	*)
		echo "unexpected gh call: $*" >&2
		exit 1
		;;
esac
FAKE_GH
chmod +x "$TMP/bin/gh"

# Create raw target files for every patched upstream path.
for p in $(grep -h '^+++ b/' "$ROOT"/patches/*.patch | sed 's#^+++ b/##' | sort -u); do
	mkdir -p "$TMP/raw/$(dirname "$p")"
	awk 'BEGIN { for (i = 1; i <= 160; i++) printf "line %d of target\n", i }' > "$TMP/raw/$p"
done

FROM="1111111111111111111111111111111111111111"
TO="2222222222222222222222222222222222222222"
cat > "$TMP/project-compare.json" <<JSON
{"status":"ahead","total_commits":2,"commits":[{"sha":"aaaaaaaaaaaa","commit":{"message":"cache: update\nbody"}},{"sha":"bbbbbbbbbbbb","commit":{"message":"patches: adjust"}}],"files":[{"filename":"cache/engine.go","status":"modified","additions":5,"deletions":2,"patch":"@@ -1 +1 @@\n-old\n+new"},{"filename":"cache/engine_test.go","status":"added","additions":100,"deletions":0,"patch":"@@ -0,0 +1 @@\n+test"},{"filename":"README.md","status":"modified","additions":1,"deletions":0,"patch":"@@ -1 +1 @@\n-a\n+b"}]}
JSON
cat > "$TMP/upstream-compare.json" <<'JSON'
{"status":"ahead","ahead_by":1,"total_commits":1,"commits":[{"sha":"cccccccccccc","commit":{"message":"upstream change"}}],"files":[{"filename":"proxy/proxy.go","status":"modified","additions":3,"deletions":1,"patch":"@@ -1,2 +1,4 @@\n context\n+added\n"}]}
JSON

run_project() {
	: > "$TMP/gh.log"; : > "$TMP/out"; : > "$TMP/err"
	GH_TOKEN="test-token" GITHUB_REPOSITORY="example/repo" \
		FAKE_GH_LOG="$TMP/gh.log" FAKE_PROJECT_COMPARE="$TMP/project-compare.json" \
		PATH="$TMP/bin:/usr/local/bin:/usr/bin:/bin" \
		sh ./scripts/project-change-summary.sh "$1" "$2" >"$TMP/out" 2>"$TMP/err"
}

if run_project "$FROM" "$FROM" && jq -e '.status == "identical" and (.commits | length) == 0' "$TMP/out" >/dev/null 2>&1; then
	ok "project diff: identical commits produce identical summary"
else
	bad "project diff identical failed: $(cat "$TMP/err" 2>/dev/null)"
fi
if run_project "$FROM" "$TO" &&
	jq -e '.status == "ahead" and (.commits | length) == 2 and (.files | length) == 3 and
		(.files | index("cache/engine_test.go")) != null and
		(.patches | length) == 1 and .patches[0].filename == "cache/engine.go"' "$TMP/out" >/dev/null 2>&1; then
	ok "project diff: compare summary keeps commits, files and production cache/patches diffs"
else
	bad "project diff changed failed: $(cat "$TMP/err" 2>/dev/null) $(cat "$TMP/out" 2>/dev/null)"
fi
if ( GH_TOKEN="test-token" GITHUB_REPOSITORY="example/repo" FAKE_GH_FAIL=1 \
	PATH="$TMP/bin:/usr/local/bin:/usr/bin:/bin" \
	sh ./scripts/project-change-summary.sh "$FROM" "$TO" ) >/dev/null 2>&1; then
	bad "project diff: API failure accepted"
else
	ok "project diff: API failure fails closed"
fi

run_evidence() {
	status="$1"; basetag="$2"; basesha="$3"; basepver="$4"; basepsha="$5"
	: > "$TMP/gh.log"
	rm -rf "$TMP/evidence"
	GH_TOKEN="test-token" GITHUB_REPOSITORY="example/repo" \
		FAKE_GH_LOG="$TMP/gh.log" FAKE_RAW_DIR="$TMP/raw" \
		FAKE_UPSTREAM_COMPARE="$TMP/upstream-compare.json" \
		FAKE_PROJECT_COMPARE="$TMP/project-compare.json" \
		PATH="$TMP/bin:/usr/local/bin:/usr/bin:/bin" \
		sh ./scripts/ai-compat-evidence.sh \
		--baseline-status "$status" \
		--baseline-upstream-tag "$basetag" \
		--baseline-upstream-commit "$basesha" \
		--baseline-project-version "$basepver" \
		--baseline-project-commit "$basepsha" \
		--upstream-tag 2026.12.3 \
		--upstream-commit 3333333333333333333333333333333333333333 \
		--current-project-version 0.1.0 \
		--current-project-commit "$TO" \
		--out-dir "$TMP/evidence" >"$TMP/eout" 2>"$TMP/eerr"
}

if run_evidence available 2026.12.2 73fc76dfd2d2af8e9714d0b31fbb81b95e4f40df 0.1.0 "$FROM" &&
	jq -e '.status == "ahead" and (.patched_files | length) == 1' "$TMP/evidence/upstream-change-summary.json" >/dev/null 2>&1 &&
	jq -e '.status == "ahead" and (.patches | length) == 1' "$TMP/evidence/project-change-summary.json" >/dev/null 2>&1 &&
	[ "$(sed -n '1p' "$TMP/evidence/current-upstream-context.txt")" = "status=complete" ] &&
	grep -Fq '### file: proxy/proxy.go' "$TMP/evidence/current-upstream-context.txt" &&
	grep -Fq 'compare/2026.12.2...2026.12.3' "$TMP/gh.log" &&
	grep -Fq "compare/$FROM...$TO" "$TMP/gh.log" &&
	grep -Fq 'contents/proxy/proxy.go?ref=2026.12.3' "$TMP/gh.log"; then
	ok "evidence available: builds upstream+project diffs and current target context"
else
	bad "evidence available failed: $(cat "$TMP/eerr" 2>/dev/null)"
fi
if run_evidence none '' '' '' '' &&
	jq -e '.status == "no_baseline" and .baseline_status == "none"' "$TMP/evidence/upstream-change-summary.json" >/dev/null 2>&1 &&
	jq -e '.status == "no_baseline"' "$TMP/evidence/project-change-summary.json" >/dev/null 2>&1 &&
	[ "$(sed -n '1p' "$TMP/evidence/current-upstream-context.txt")" = "status=complete" ] &&
	! grep -Fq 'compare/' "$TMP/gh.log"; then
	ok "evidence none: no baseline skips compares and still collects current target context"
else
	bad "evidence none failed: $(cat "$TMP/eerr" 2>/dev/null)"
fi
if run_evidence incomplete '' '' '' '' &&
	jq -e '.status == "no_baseline" and .baseline_status == "incomplete"' "$TMP/evidence/upstream-change-summary.json" >/dev/null 2>&1 &&
	! grep -Fq 'compare/' "$TMP/gh.log"; then
	ok "evidence incomplete: incomplete baseline degrades to current-only evidence"
else
	bad "evidence incomplete failed: $(cat "$TMP/eerr" 2>/dev/null)"
fi
if ( GH_TOKEN="test-token" GITHUB_REPOSITORY="example/repo" FAKE_GH_LOG="$TMP/gh.log" \
	FAKE_RAW_DIR="$TMP/missing-raw" FAKE_UPSTREAM_COMPARE="$TMP/upstream-compare.json" \
	FAKE_PROJECT_COMPARE="$TMP/project-compare.json" PATH="$TMP/bin:/usr/local/bin:/usr/bin:/bin" \
	sh ./scripts/ai-compat-evidence.sh --baseline-status none --upstream-tag 2026.12.3 \
	--upstream-commit 3333333333333333333333333333333333333333 \
	--current-project-version 0.1.0 --current-project-commit "$TO" \
	--out-dir "$TMP/evidence-fail" ) >/dev/null 2>&1; then
	bad "evidence: missing target source accepted"
else
	ok "evidence: target source fetch failure fails closed"
fi

# Oversized context must be marked truncated for the AI gate to reject.
mkdir -p "$TMP/raw-big/proxy"
for p in $(grep -h '^+++ b/' "$ROOT"/patches/*.patch | sed 's#^+++ b/##' | sort -u); do
	mkdir -p "$TMP/raw-big/$(dirname "$p")"
	awk 'BEGIN { for (i = 1; i <= 160; i++) printf "line %d of target\n", i }' > "$TMP/raw-big/$p"
done
awk 'BEGIN { pad = ""; for (j = 0; j < 2000; j++) pad = pad "x"; for (i = 1; i <= 400; i++) printf "huge %d %s\n", i, pad }' > "$TMP/raw-big/proxy/proxy.go"
if ( GH_TOKEN="test-token" GITHUB_REPOSITORY="example/repo" FAKE_GH_LOG="$TMP/gh.log" \
	FAKE_RAW_DIR="$TMP/raw-big" FAKE_UPSTREAM_COMPARE="$TMP/upstream-compare.json" \
	FAKE_PROJECT_COMPARE="$TMP/project-compare.json" PATH="$TMP/bin:/usr/local/bin:/usr/bin:/bin" \
	sh ./scripts/ai-compat-evidence.sh --baseline-status none --upstream-tag 2026.12.3 \
	--upstream-commit 3333333333333333333333333333333333333333 \
	--current-project-version 0.1.0 --current-project-commit "$TO" \
	--out-dir "$TMP/evidence-big" ) >/dev/null 2>&1 &&
	[ "$(sed -n '1p' "$TMP/evidence-big/current-upstream-context.txt")" = "status=truncated" ]; then
	ok "evidence: oversized current context is marked truncated"
else
	bad "evidence: oversized current context not marked truncated"
fi

if [ "$fail" -ne 0 ]; then
	echo "CI AI evidence tests: FAILED" >&2
	exit 1
fi
echo "CI AI evidence tests: OK"
