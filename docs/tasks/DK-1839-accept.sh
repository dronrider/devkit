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
write_check_log validator devkitctl test internal -v -run '^Test(ReviewAuditIntegrationRefreshAndMissingInputs|AgentctlAttestRecordsPublication|RuntimePublication|ObservationFailureWait|NameHardLink|NameAssignmentHandler|NameNew|NameDurableJSON|NameAtomicJSON|NameApplicability|Refresh)'
write_check_log observer devkitctl test tools/agentctl -v -run '^Test(ObserverFailureKeepsCausesOutOfDiagnostic|ObserverSigningFailureRespectsOverallDeadline|ReviewAttestationIsBoundToAssignment|AttestBatches|AttestRequiredTargets)'
write_check_log resume devkitctl test tools/taskctl -v -run '^Test(ReviewAuditTemplate|ReviewResume|ReviewCleanCLI|ReviewCleanRequires)'
write_check_log build go -C tools/taskctl build -o "$logs/taskctl" .
write_check_log queue env DEVKIT_TEST_TASKCTL="$logs/taskctl" python3 -B kit/skills/review/audit_progress_test.py -v
grep -q '^test_analyzer_limit_is_saved_without_repeating_the_job .* ok$' "$logs/queue.log" || {
    printf 'Проверка очереди с taskctl не выполнена. См. %s/queue.log\n' "$logs" >&2
    exit 1
}
write_check_log gate devkitctl test tools/shipctl -v -run '^Test(PushAudit|MergeAuditRefuses)'
write_check_log dashboard devkitctl test tools/dashboard -v -run '^TestTaskAuditWait'
if ! grep -Eq '^--- PASS: TestTaskAuditWaitBrowser([[:space:]]|$)' "$logs/dashboard.log"; then
    printf 'Проверка в браузере пропущена. Нужны Chrome, Node.js и Playwright.\n' >&2
    exit 1
fi
printf 'Сценарий DK-1839 прошёл. Журналы в %s\n' "$logs"
