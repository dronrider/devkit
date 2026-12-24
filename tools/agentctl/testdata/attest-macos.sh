#!/bin/bash
# Run on a disposable GitHub-hosted macOS guest with passwordless sudo.
set -Eeuo pipefail
trap 'status=$?; echo "Сбой сценария на строке $LINENO (код $status)" >&2' ERR
test "${GITHUB_ACTIONS:-}" = true
test "$(uname -s)" = Darwin
git_environment_variables=$(/usr/bin/git rev-parse --local-env-vars)
while IFS= read -r git_environment_variable; do
    unset "$git_environment_variable"
done <<< "$git_environment_variables"
root=$(/usr/bin/git rev-parse --show-toplevel)
work=$(mktemp -d /private/tmp/dk-runtime-mac.XXXXXX)
protected=$(sudo -n mktemp -d /private/var/db/dk-runtime-system.XXXXXX)
cleanup() {
    if [ -n "${label:-}" ]; then
        sudo -n /bin/launchctl bootout "system/$label" 2>/dev/null || true
    fi
    if [ -n "${doctor_devkit:-}" ]; then
        /usr/bin/git -C "$root" worktree remove --force "$doctor_devkit" 2>/dev/null || true
    fi
}
trap cleanup EXIT

mkdir "$work/bin"
(cd "$root/tools/agentctl" && go build -o "$work/bin/agentctl" .)
(cd "$root/tools/taskctl" && go build -o "$work/bin/taskctl" .)
sudo -n chmod 0755 "$protected"
sudo -n install -o root -g wheel -m 0755 "$work/bin/agentctl" "$protected/agentctl"
sudo -n install -d -o root -g wheel -m 0755 "$protected/rules"
for file in RULES.md RULES.architecture.md RULES.style.md; do
    sudo -n install -o root -g wheel -m 0644 "$root/$file" "$protected/rules/$file"
done
export DEVKIT_HOME="$root"
export DEVKIT_HARNESS=claude-code
export PATH="$work/bin:$PATH"
export HOME="$work/home"
mkdir -p "$HOME/.devkit"
cat > "$HOME/.devkit/harness.local" <<'EOF'
default = "claude-code"
enabled = ["claude-code"]

[claude-code]
mini = "fixture-mini"
base = "fixture-review"
pro = "fixture-pro"
max = "fixture-max"
EOF
origin="$protected/source.git"
sudo -n /usr/bin/git init -q --bare --initial-branch=main "$origin"
checkout="$work/project"
/usr/bin/git init -q --initial-branch=main "$checkout"
cd "$checkout"
/usr/bin/git config user.name 'Runtime fixture'
/usr/bin/git config user.email 'runtime@example.invalid'
/usr/bin/git remote add origin "$origin"
/usr/bin/git commit -q --allow-empty -m base
/usr/bin/git checkout -qb rx-937
mkdir -p docs/tasks
cat > docs/TASKS.md <<'EOF'
## In progress

| ID | Задача | Тип | P | R | Цена | Ссылка |
|---|---|---|---|---|---|---|
| RX-937 | Проверка записи и результата | task | P3 | 5 (0+3+0+0+2) | S | [tasks/RX-937.md](tasks/RX-937.md) |

## Check

## Backlog

## Blocked
EOF
printf '# Проверка записи и результата\n\n## DoD\n\nОбе цели подтверждены.\n' > docs/tasks/RX-937.md
cat > sample.go <<'EOF'
package fixture

var memo = "empty"

func SetMemo(value string, enabled bool) {
    if enabled {
        memo = value
    }
}

func ReadMemo() string {
    return memo
}

func CreateNote(value string) string {
    return "note:" + value
}

func passNote(value string) string {
    return value
}

func dispatch(input string) string {
    return passNote(CreateNote(input))
}
EOF
/usr/bin/git add .
/usr/bin/git commit -qm 'RX-937 add fixture code'

publish() {
    /usr/bin/git bundle create "$work/source.bundle" --all
    sudo -n /usr/bin/git --git-dir "$origin" fetch -q "$work/source.bundle" \
        refs/heads/main:refs/heads/main refs/heads/rx-937:refs/heads/rx-937
}
publish
bundle="$work/setup.json"
undersized_bundle="$work/setup-undersized.json"
python3 - "$bundle" "$undersized_bundle" "$origin" "$protected" "$checkout" <<'PY'
import getpass
import json
import sys

bundle, undersized, origin, protected, checkout = sys.argv[1:]
settings = dict(origin=origin, source=origin, standards=protected + '/rules',
                task_prefix='RX', user=getpass.getuser(), checkout=checkout)
with open(bundle, 'w') as output:
    json.dump(settings, output)
with open(undersized, 'w') as output:
    json.dump(dict(settings, max_assignments=1), output)
PY
project=$(printf '%s' "$origin" | shasum -a 256 | cut -d' ' -f1)
label="ru.devkit.devkit-rt-${project:0:16}"
account="dkrt-${project:0:16}"
state="/private/var/db/devkit-style/$project"
profile="/etc/devkit/style-runtime/$project.json"
signers="/etc/devkit/style-runtime/$project.allowed_signers"

if sudo -n "$protected/agentctl" attest-setup-local "$undersized_bundle" > "$work/undersized.log" 2>&1; then
    echo 'установщик принял лимит, которого не хватит на пробы и первое назначение' >&2
    exit 1
fi
grep -F 'max_assignments должен быть не меньше 3' "$work/undersized.log"
test ! -e "$profile"
test ! -e "$state"
sudo -n /bin/sh -c 'umask 077; exec "$@"' sh "$protected/agentctl" attest-setup-local "$bundle"
uid=$(id -u "$account")
cp "$signers" "$work/signers"
python3 "$root/tools/devkitctl/devkitctl.py" runtime-setup \
    --mode local --config "$bundle" --admin-agentctl "$protected/agentctl" -C "$checkout"
test "$uid" = "$(id -u "$account")"
cmp "$signers" "$work/signers"
test ! -r "$state/signing-key"
socket=$(python3 -c 'import json, sys; print(json.load(open(sys.argv[1]))["socket"])' "$profile")
(cd / && sudo -n -u nobody /usr/bin/python3 - "$socket") <<'PY'
import json
import socket
import sys

with socket.socket(socket.AF_UNIX) as client:
    client.settimeout(5)
    client.connect(sys.argv[1])
    with client.makefile() as response:
        answer = json.load(response)
        assert answer["error"].startswith("нет права"), answer
        assert answer["evidence"] is None, answer
print("Служба отклонила подключение чужого UID")
PY
sudo -n /bin/launchctl kickstart -k "system/$label"
python3 "$root/tools/devkitctl/devkitctl.py" runtime-setup \
    --mode local --config "$bundle" --admin-agentctl "$protected/agentctl" -C "$checkout"
cmp "$signers" "$work/signers"

doctor_checkout="$work/doctor-project"
doctor_devkit="$work/devkit-doctor"
/usr/bin/git -C "$root" worktree add -q --detach "$doctor_devkit" HEAD
/usr/bin/git clone -q "$checkout" "$doctor_checkout"
/usr/bin/git -C "$doctor_checkout" remote set-url origin "$origin"
doctor_python=$(command -v python3)
repair_profile() {
    PATH="$work/bin:/usr/bin:/bin:/usr/sbin:/sbin" "$doctor_python" - \
        "$doctor_devkit/tools/devkitctl/devkitctl.py" doctor --fix --runtime \
        --admin-agentctl "$protected/agentctl" -C "$doctor_checkout" > "$work/doctor.log" 2>&1 <<'PY' || true
import faulthandler
from pathlib import Path
import runpy
import sys

sys.argv = sys.argv[1:]
sys.path.insert(0, str(Path(sys.argv[0]).parent))
faulthandler.dump_traceback_later(120, exit=True)
runpy.run_path(sys.argv[0], run_name='__main__')
PY
    grep -E 'независимая проверка|закреплённый ключ|^Timeout|^[[:space:]]+File ' "$work/doctor.log" || true
}
sudo -n mv "$profile" "$protected/client-profile.json"
repair_profile
grep -qF 'восстановлен профиль' "$work/doctor.log"
test -f "$profile"
cmp "$signers" "$work/signers"
ssh-keygen -q -t ed25519 -N '' -f "$work/other-signer"
awk 'NR == FNR {principal = $1 " " $2; next} {print principal, $1, $2}' \
    "$work/signers" "$work/other-signer.pub" > "$work/conflicting-signers"
sudo -n install -o root -g wheel -m 0644 "$work/conflicting-signers" "$signers"
sudo -n rm "$profile"
repair_profile
grep -qF 'проба не подтвердила закреплённый ключ' "$work/doctor.log"
test ! -e "$profile"
cmp "$signers" "$work/conflicting-signers"
sudo -n install -o root -g wheel -m 0644 "$work/signers" "$signers"
sudo -n mv "$protected/client-profile.json" "$profile"

audit=docs/tasks/RX-937.review-audit.json
prepare_audit() {
    taskctl review audit RX-937 --base main "$@"
    python3 - "$audit" <<'PY'
import json
from pathlib import Path
import sys

path = Path(sys.argv[1])
report = json.loads(path.read_text())
rule = next(item for item in report["rules"] if item["id"].endswith(":STYLE-001"))
checks = {"SetMemo": "writes", "CreateNote": "result"}
rule["applicability"] = "applicable"
rule["evidence"] = [
    dict(object=t["object"], check=checks[t["symbol"]], result="pending", location=t["location"],
         observation="Цель назначена для автоматического прогона.")
    for t in rule["targets"] if t["symbol"] in checks
]
assert len(rule["evidence"]) == 2, rule["targets"]
path.write_text(json.dumps(report, ensure_ascii=False))
PY
    for previous in "$audit".previous-*; do
        if [ -f "$previous" ]; then
            mv "$previous" "$work/"
        fi
    done
    /usr/bin/git add "$audit"
    /usr/bin/git commit -qm 'RX-937 publish audit assignment'
    publish
}

prepare_audit
agentctl attest RX-937
cp "$audit" "$work/previous-audit.json"
/usr/bin/git restore -- "$audit"
sed -i '' 's/"note:" + value/value + ":updated"/' sample.go
/usr/bin/git add sample.go
/usr/bin/git commit -qm 'RX-937 change result'
prepare_audit --refresh
cp "$work/previous-audit.json" "$audit"
if taskctl review audit-check RX-937 > "$work/stale.log" 2>&1; then
    echo 'Ошибка: старый отчёт принят для новой ревизии' >&2
    exit 1
fi
grep -E 'изменил|отличается|должен быть предком' "$work/stale.log"
/usr/bin/git restore -- "$audit"
agentctl attest RX-937
python3 - "$audit" "$work/previous-audit.json" <<'PY'
import json
from pathlib import Path
import sys

def observations(path):
    report = json.loads(Path(path).read_text())
    rule = next(item for item in report["rules"] if item["id"].endswith(":STYLE-001"))
    return {
        row["check"]: json.loads(row["object_comparison"]["proof"]["runtime"]["payload"])
        for row in rule["evidence"]
    }

current, previous = map(observations, sys.argv[1:])
assert set(current) == set(previous) == {'writes', 'result'}
for check, observed in current.items():
    assert observed["commit"] != previous[check]["commit"], observed
    assert observed["read"]["value"] != observed["negative"]["read"]["value"], observed
    print(check, observed["object"], observed["commit"], observed["read"]["value"],
          observed["negative"]["read"]["value"])
assert current['result']['read']['value'].endswith(':updated')
PY
