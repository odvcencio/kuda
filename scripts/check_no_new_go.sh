#!/usr/bin/env bash
# Enforce the Spartan pure-Kuda policy: zero new .go files and zero net Go line growth.
# Usage: bash scripts/check_no_new_go.sh [base-ref]
set -euo pipefail

base="${1:-origin/main}"
if ! git rev-parse --verify --quiet "$base^{commit}" >/dev/null; then
    echo "check_no_new_go: base ref '$base' not found" >&2
    exit 2
fi

fail=0

# 1. Reject any newly added .go file (committed, staged, or untracked).
added_committed="$(git diff --diff-filter=A --name-only "$base"...HEAD -- '*.go')"
added_staged="$(git diff --cached --diff-filter=A --name-only -- '*.go')"
added_untracked="$(git ls-files --others --exclude-standard -- '*.go')"
all_added="$(printf '%s\n%s\n%s\n' "$added_committed" "$added_staged" "$added_untracked" | sed '/^$/d' | sort -u)"

if [[ -n "$all_added" ]]; then
    echo "check_no_new_go: FAIL — new .go files are forbidden in odvcencio/kuda:" >&2
    while IFS= read -r path; do
        echo "  + $path" >&2
    done <<< "$all_added"
    fail=1
fi

# 2. Check net Go line delta (added <= deleted) on both committed diff and working tree.
check_numstat() {
    local label="$1"
    local refspec="$2"
    local stats added=0 deleted=0 net=0 a d _
    if [[ "$refspec" == *...* ]]; then
        stats="$(git diff --numstat "$refspec" -- '*.go')"
    else
        stats="$(git diff --numstat "$refspec" -- '*.go')"
    fi
    while IFS=$'\t' read -r a d _; do
        [[ -z "${a:-}" ]] && continue
        [[ "$a" == "-" || "$d" == "-" ]] && continue
        added=$((added + a))
        deleted=$((deleted + d))
    done <<< "$stats"
    net=$((added - deleted))
    printf 'check_no_new_go [%s]: added=%d deleted=%d net=%+d\n' "$label" "$added" "$deleted" "$net"
    if (( net > 0 )); then
        echo "check_no_new_go: FAIL — net Go line growth ($net > 0) in $label diff" >&2
        fail=1
    fi
}

check_numstat "committed" "$base...HEAD"
check_numstat "worktree" "$base"

if (( fail != 0 )); then
    echo "Write new features in pure Kuda (kudac/*.kd, stdlib/*.kd, x/*.kd). See AGENTS.md section 0." >&2
    exit 1
fi

echo "check_no_new_go: PASS"
