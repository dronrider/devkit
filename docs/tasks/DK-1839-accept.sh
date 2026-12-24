#!/bin/sh
set -eu

root=$(git -C "$(dirname "$0")" rev-parse --show-toplevel)
logs=$(mktemp -d "${TMPDIR:-/tmp}/dk1839-accept.XXXXXX")
logs=$(CDPATH= cd "$logs" && pwd -P)
printf 'Журналы приёмки в %s\n' "$logs"
cd "$root"
printf 'Проверяемый коммит %s\n' "$(git rev-parse HEAD)"
go version

write_check_log() {
    name=$1
    shift
    check_log="$logs/$name.log"
    if "$@" > "$check_log" 2>&1; then
        printf 'Проверка %s прошла\n' "$name"
    else
        tail -n 80 "$check_log"
        return 1
    fi
}

write_check_log before sh docs/tasks/DK-1839-repro.sh
write_check_log validator devkitctl test internal -v -run '^Test(AgentctlAttestRecordsPublication|RuntimePublication|ObservationFailureWait|NameHardLink|NameAssignmentHandler|NameNew|NameDurableJSON|NameAtomicJSON|NameApplicability|Refresh)'
write_check_log observer devkitctl test tools/agentctl -v -run '^Test(AttestBatches|AttestRequiredTargets)'
write_check_log resume devkitctl test tools/taskctl -v -run '^Test(ReviewResume|ReviewCleanCLI|ReviewCleanRequires)'
write_check_log gate devkitctl test tools/shipctl -v -run '^Test(PushAudit|MergeAuditRefuses)'
write_check_log dashboard devkitctl test tools/dashboard -v -run '^TestTaskAuditWait'
if ! grep -Eq '^--- PASS: TestTaskAuditWaitBrowser([[:space:]]|$)' "$logs/dashboard.log"; then
    printf 'Проверка в браузере пропущена. Нужны Chrome, Node.js и Playwright.\n' >&2
    exit 1
fi
printf 'Сценарий DK-1839 прошёл. Журналы в %s\n' "$logs"
