#!/bin/sh
set -eu

root=$(git -C "$(dirname "$0")" rev-parse --show-toplevel)
fixtures="$root/internal/reviewaudit/testdata/dk1839_repro_test.go"
lab=$(mktemp -d "${TMPDIR:-/tmp}/dk1839.XXXXXX")
lab=$(CDPATH= cd "$lab" && pwd -P)
printf 'Журналы прогона в %s\n' "$lab"

export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
export GOWORK=off
historical=49ab00fdaad4f6e1a67d9dd79e576506acb5c15f
validator=ce0d631d7c49c88c41535e15657b25ce09dd58f7

git clone --shared --no-checkout "$root" "$lab/historical"
git -C "$lab/historical" remote remove origin
git -C "$lab/historical" switch --detach "$historical"
git -C "$lab/historical" worktree add --detach "$lab/validator" "$validator"

go version
(
    cd "$lab/historical/tools/taskctl"
    go build -o "$lab/taskctl" .
)
(
    cd "$lab/historical"
    time -p "$lab/taskctl" review audit-progress DK-1836 \
        --summary docs/tasks/DK-1836.md --json > "$lab/progress.json"
    check=0
    time -p "$lab/taskctl" review audit-check DK-1836 > "$lab/check.log" 2>&1 || check=$?
    test "$check" -eq 1
    grep -E 'ARCH-013.*pending' "$lab/check.log"
    grep -E 'STYLE-001.*pending' "$lab/check.log"
    test -z "$(git status --porcelain)"
)

python3 - "$lab" "$fixtures" "$historical" <<'PYTHON'
import json
from collections import Counter
from pathlib import Path
import sys

lab = Path(sys.argv[1])
progress = json.loads((lab / "progress.json").read_text())
expected = {
    "targets_total": 407,
    "closed": 197,
    "missing": 180,
    "pending": 30,
    "rejected": 0,
    "files_total": 49,
    "files_ready": 34,
}
actual = {key: progress[key] for key in expected}
assert actual == expected, actual
assert progress["head_sha"] == sys.argv[3], progress["head_sha"]
report = json.loads(
    (lab / "historical/docs/tasks/DK-1836.review-audit.json").read_text()
)
rules = Counter(rule["result"] for rule in report["rules"])
assert rules == {"checked": 77, "pending": 21}, rules
style = next(rule for rule in report["rules"] if rule["id"] == "common-style:STYLE-001")
pending = Counter(entry["check"] for entry in style["evidence"] if entry["result"] == "pending")
assert pending == {"writes": 30, "result": 2}, pending
print("STYLE-001", actual, "pending checks", dict(pending), "rules", dict(rules), flush=True)

target = lab / "validator/internal/reviewaudit/dk1839_repro_test.go"
(lab / "overlay.json").write_text(json.dumps({"Replace": {str(target): sys.argv[2]}}))
PYTHON

(
    cd "$lab/validator/internal"
    go test -overlay "$lab/overlay.json" -count=1 -run '^TestDK1839' -v ./reviewaudit
)
