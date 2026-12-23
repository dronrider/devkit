#!/bin/sh
set -eu

root=$(git -C "$(dirname "$0")" rev-parse --show-toplevel)
logs=$(mktemp -d "${TMPDIR:-/tmp}/dk1839-accept.XXXXXX")
logs=$(CDPATH= cd "$logs" && pwd -P)
printf 'Журналы приёмки в %s\n' "$logs"
cd "$root"
printf 'Проверяемый коммит %s\n' "$(git rev-parse HEAD)"
go version

run() {
    name=$1
    shift
    if "$@" > "$logs/$name.log" 2>&1; then
        printf 'Проверка %s прошла\n' "$name"
    else
        tail -n 80 "$logs/$name.log"
        return 1
    fi
}

run before sh docs/tasks/DK-1839-repro.sh
run validator devkitctl test internal -v -run '^Test(AgentctlAttestRecordsPublication|RuntimePublication|NameHardLink|NameAssignmentHandler|NameNew|NameDurableJSON|NameAtomicJSON|NameApplicability|Refresh)'
run observer devkitctl test tools/agentctl -v -run '^TestAttestBatches'
run resume devkitctl test tools/taskctl -v -run '^Test(ReviewResume|ReviewCleanCLI|ReviewCleanRequires)'
run gate devkitctl test tools/shipctl -v -run '^Test(PushAudit|MergeAuditRefuses)'
run dashboard devkitctl test tools/dashboard -v -run '^TestTaskAuditWait'
if ! grep -Eq '^--- PASS: TestTaskAuditWaitBrowser([[:space:]]|$)' "$logs/dashboard.log"; then
    printf 'Проверка в браузере пропущена. Нужны Chrome, Node.js и Playwright.\n' >&2
    exit 1
fi
printf 'Сценарий DK-1839 прошёл. Журналы в %s\n' "$logs"
