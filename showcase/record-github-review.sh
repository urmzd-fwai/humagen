#!/bin/sh
# Render the fixture review, then capture its verdict and finding titles.
set -eu

cd "$(dirname "$0")/.."
report=$(go run ./examples/github-review)
capture=$(mktemp)
trap 'rm -f "$capture"' EXIT
printf '\033[38;2;246;153;149m$\033[0m go run ./examples/github-review\n\n' > "$capture"
printf '%s\n' "$report" | awk '
  /^\*\*Needs changes:/ {
    sub(/^\*\*/, "")
    sub(/:.*/, "")
    printf "%-12s %s\n", "Verdict", $0
  }
  /^\*\*[0-9]+[.] / {
    sub(/^\*\*[0-9]+[.] /, "")
    sub(/\*\*$/, "")
    title = $0
  }
  /^<sub>/ {
    sub(/^<sub>/, "")
    sub(/<\/sub>$/, "")
    printf "%-12s %s\n", $0, title
  }
' >> "$capture"
HUMAGEN_REVIEW_CAPTURE="$capture" anyshot run --config showcase/github-review.toml --scene github-review
