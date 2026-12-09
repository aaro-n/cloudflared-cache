#!/bin/sh
# Read-only validation of the docs/review decision register.
# Never writes to the input documents; treats them as data.
set -eu
cd "$(dirname "$0")/.."
exec go run \
  scripts/decisioncheck/main.go \
  scripts/decisioncheck/model.go \
  scripts/decisioncheck/parse.go \
  scripts/decisioncheck/markdown.go \
  scripts/decisioncheck/validate.go \
  scripts/decisioncheck/checks.go \
  -root .
