#!/bin/bash
set -euo pipefail
umask 022
export PATH=/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin
# Run as root on a disposable Debian VM with systemd, Git, OpenSSH and Go.
if [ "$#" -ne 2 ]; then
    echo "usage: bash DK-1836-debian.sh <release.tar.gz> <rules.tar.gz>" >&2
    exit 2
fi
git_environment_variables=$(git rev-parse --local-env-vars)
while IFS= read -r git_environment_variable; do
    unset "$git_environment_variable"
done <<< "$git_environment_variables"
release=$(realpath "$1")
rules=$(realpath "$2")
base=/srv/dk1836-stand
test ! -e "$base"
adduser --quiet --system --group dk1836sign
adduser --quiet --system --group dk1836team
id -u dkclient1 >/dev/null 2>&1 || useradd -m -s /bin/sh dkclient1
id -u dkclient2 >/dev/null 2>&1 || useradd -m -s /bin/sh dkclient2
id -u dkrequests >/dev/null 2>&1 || useradd -m -s /bin/sh -G dk1836team dkrequests
usermod -a -G dk1836sign dkclient1
install -d -m 0755 "$base" "$base/rules" /usr/local/bin
tar --no-same-owner --no-same-permissions -xzf "$release" -C /usr/local/bin
tar --no-same-owner --no-same-permissions -xzf "$rules" -C "$base/rules"
agentctl --version
export DEVKIT_HOME="$base/rules"
export DEVKIT_HARNESS=claude-code
git_config() {
    git config user.name 'Test publisher'
    git config user.email publisher@example.invalid
}
task_id=RX-941
prepare() {
    name=$1
    service_user=$2
    project_checkout="$base/$name"
    git init -q -b main "$project_checkout"
    git init -q --bare "$project_checkout.git"
    git -C "$project_checkout.git" symbolic-ref HEAD refs/heads/main
    cd "$project_checkout"
    git_config
    git remote add origin "$project_checkout.git"
    mkdir -p docs/tasks
    cat > docs/TASKS.md <<'BOARD'
## In progress

| ID | Задача | Тип | P | R | Цена | Ссылка |
|---|---|---|---|---|---|---|
| RX-941 | Наблюдение | task | P3 | 5 (0+3+0+0+2) | S | [tasks/RX-941.md](tasks/RX-941.md) |

## Check

## Backlog

## Blocked
BOARD
    cat > "docs/tasks/$task_id.md" <<'CARD'
# Наблюдение

## Что происходит

Стенд проверяет работу независимой службы.

## Чего хотим

После вызова значение меняется и читается.

## DoD

Наблюдение и отличимый контроль.

## Приёмка

- вид: agent

## Ход работы

Проверка.

## Сценарий проверки

Проверить, что выключенное условие сохраняет последнее записанное значение.

```sh
GO111MODULE=off go test
```
CARD
    printf '# Архив задач\n' > docs/TASKS-archive.md
    git add .
    git commit -qm 'base'
    git push -q origin main
    git checkout -qb rx-941
    cat > packet.go <<'GO'
package sample

var memo = "idle"

func SetMemo(input string, enabled bool) {
	if enabled {
		memo = "store:" + input
	}
}

func ReadMemo() string {
	return memo
}

func CreateNote(input string) string {
	return "note:" + input
}

func useNote(input string) string {
	return input
}

func dispatch(input string) string {
	return useNote(CreateNote(input))
}
GO
    cat > packet_test.go <<'GO'
package sample

import "testing"

func TestMemoCondition(t *testing.T) {
	SetMemo("enabled", true)
	SetMemo("disabled", false)
	if got := ReadMemo(); got != "store:enabled" {
		t.Fatalf("got memo %q", got)
	}
}
GO
    git add packet.go packet_test.go
    git commit -qm 'RX-941 code'
    prepare_audit
    install -d -m 0700 -o "$service_user" -g "$service_user" "$base/$name-state"
    install -d -m 2750 -o "$service_user" -g "$service_user" "$base/$name-sockets"
    python3 - "$base" "$name" > "$base/$name-service.json" <<'PY'
import json
import sys
root, name = sys.argv[1:]
json.dump(dict(origin=f"{root}/{name}.git", source=f"{root}/{name}.git",
               task_prefix="RX", standards=f"{root}/rules", state=f"{root}/{name}-state",
               socket=f"{root}/{name}-sockets/review.sock", runner=f"{name}-review"), sys.stdout)
PY
    runuser -u "$service_user" -- agentctl attest-init "$base/$name-service.json" > "$base/$name-signer"
    systemd-run --quiet --unit "dk1836-$name" --uid "$service_user" --gid "$service_user" -p NoNewPrivileges=yes       -p MemoryMax=768M -p TasksMax=32 agentctl attest-serve "$base/$name-service.json"
    if [ "$name" = personal ]; then
        test -z "$(runuser -u dkclient1 -- find "$base/$name-state" -maxdepth 1 -name signing-key 2>/dev/null || true)"
    fi
}
prepare_audit() {
    taskctl review audit "$task_id" --base main "$@"
    python3 - "docs/tasks/$task_id.review-audit.json" <<'PY'
import json
from pathlib import Path
import sys
p = Path(sys.argv[1])
r = json.loads(p.read_text())
rule = next(it for it in r["rules"] if it["id"].endswith(":STYLE-001"))
checks = {"SetMemo": "writes", "CreateNote": "result"}
rule["applicability"] = "applicable"
rule["evidence"] = [dict(object=e["object"], check=checks[e["symbol"]], result="pending",
                         location=e["location"], observation="Нужен прогон.")
                    for e in rule["targets"] if e["symbol"] in checks]
assert len(rule["evidence"]) == 2, rule["targets"]
p.write_text(json.dumps(r, ensure_ascii=False))
PY
    git add "docs/tasks/$task_id.review-audit.json"
    git commit -qm 'RX-941 open observations'
    git push -q origin rx-941
}
install_profile_from_bundle() {
    python3 - "$base" "$1" > "$base/$1-profile.json" <<'PY'
import json
from pathlib import Path
import sys
base, name = sys.argv[1:]
key = " ".join(Path(f"{base}/{name}-signer").read_text().split()[2:])
if name == "personal":
    profile = dict(mode="local", runner="personal-review", socket=f"{base}/{name}-sockets/review.sock")
    host = {}
else:
    profile = dict(mode="team", runner="team-review", host="127.0.0.1", user="dkrequests", port=22)
    server_key = " ".join(Path("/etc/ssh/ssh_host_ed25519_key.pub").read_text().split()[:2])
    host = {"known_hosts": f"127.0.0.1 {server_key}"}
json.dump(dict(origin=f"{base}/{name}.git", profile=profile, public_key=key, **host), sys.stdout)
PY
    agentctl attest-install "$base/$1-profile.json"
}
configure_client() {
    login=$1
    install -d -o "$login" -g "$login" -m 0700 "/home/$login/.devkit" "/home/$login/.ssh"
    cat > "/home/$login/.devkit/harness.local" <<'HARNESS'
default = "claude-code"
enabled = ["claude-code"]

[claude-code]
mini = "fixture-mini"
base = "fixture-review"
pro = "fixture-pro"
max = "fixture-max"
HARNESS
    chown "$login:$login" "/home/$login/.devkit/harness.local"
}
prepare personal dk1836sign
prepare team dk1836team
install_profile_from_bundle personal
install_profile_from_bundle personal
install_profile_from_bundle team
configure_client dkclient1
configure_client dkclient2
install -d -o dkrequests -g dk1836team -m 0700 /home/dkrequests/.ssh
for login in dkclient1 dkclient2; do
    runuser -u "$login" -- ssh-keygen -q -t ed25519 -N '' -f "/home/$login/.ssh/transport"
    printf 'restrict,command="/usr/local/bin/agentctl attest-proxy %s/team-sockets/review.sock" ' "$base" >> /home/dkrequests/.ssh/authorized_keys
    cat "/home/$login/.ssh/transport.pub" >> /home/dkrequests/.ssh/authorized_keys
done
chown dkrequests:dk1836team /home/dkrequests/.ssh/authorized_keys
chmod 0600 /home/dkrequests/.ssh/authorized_keys
for name in personal team; do
    git config --file "$base/mirror.gitconfig" --add safe.directory "$base/$name.git"
done
for login in dkclient1 dkclient2; do
    for name in personal team; do
        runuser -u "$login" -- env GIT_CONFIG_GLOBAL="$base/mirror.gitconfig" git clone --quiet -b rx-941 "$base/$name.git" "/home/$login/$name"
    done
done
runuser -u dkclient1 -- agentctl -C /home/dkclient1/personal attest-status --probe
for login in dkclient1 dkclient2; do
    runuser -u "$login" -- ssh-agent bash -c 'ssh-add "$HOME/.ssh/transport" && agentctl -C "$HOME/team" attest-status --probe'
done
runuser -u dkclient1 -- agentctl -C /home/dkclient1/personal attest RX-941
for login in dkclient1 dkclient2; do
    runuser -u "$login" -- ssh-agent bash -c 'ssh-add "$HOME/.ssh/transport" && agentctl -C "$HOME/team" attest RX-941'
done

audit=docs/tasks/RX-941.review-audit.json
for name in personal team; do
    cd "$base/$name"
    sed -i 's/"note:" + input/input + ":updated"/' packet.go
    git add packet.go
    git commit -qm 'RX-941 second revision'
    prepare_audit --refresh
done
for spec in dkclient1:personal dkclient2:team; do
    login=${spec%:*}
    name=${spec#*:}
    old="/home/$login/$name"
    new="/home/$login/$name-next"
    runuser -u "$login" -- env GIT_CONFIG_GLOBAL="$base/mirror.gitconfig" git clone --quiet -b rx-941 "$base/$name.git" "$new"
    runuser -u "$login" -- cp "$old/$audit" "$new/$audit"
    if runuser -u "$login" -- taskctl -C "$new" review audit-check RX-941 > "$base/$name-stale.log" 2>&1; then
        echo "Old receipts were unexpectedly accepted"; exit 1
    fi
    grep -E 'изменил|отличается|должен быть предком' "$base/$name-stale.log" | head -1
    runuser -u "$login" -- git -C "$new" restore "$audit"
    if [ "$name" = personal ]; then
        runuser -u "$login" -- agentctl -C "$new" attest RX-941
    else
        runuser -u "$login" -- ssh-agent bash -c 'ssh-add "$HOME/.ssh/transport" && agentctl -C "$HOME/team-next" attest RX-941'
    fi
    python3 - "$new/$audit" <<'PY'
import json
from pathlib import Path
import sys
r=json.loads(Path(sys.argv[1]).read_text())
rule=next(it for it in r["rules"] if it["id"].endswith(":STYLE-001"))
for e in rule["evidence"]:
    p=json.loads(e["object_comparison"]["proof"]["runtime"]["payload"])
    observed=(p.get("write") or p["returned"])["value"]
    print(f"{p['object']} {e['check']}: observed={observed} control={p['negative']['read']['value']}")
PY
done
sed -i '1d' /home/dkrequests/.ssh/authorized_keys
if runuser -u dkclient1 -- ssh-agent bash -c 'ssh-add "$HOME/.ssh/transport" && agentctl -C "$HOME/team" attest-status --probe'; then
    echo "Revoked user retained access"; exit 1
fi
runuser -u dkclient2 -- ssh-agent bash -c 'ssh-add "$HOME/.ssh/transport" && agentctl -C "$HOME/team-next" attest-status --probe'
systemctl stop dk1836-personal
if runuser -u dkclient1 -- agentctl -C /home/dkclient1/personal-next attest-status --probe; then
    echo "Stopped service showed ready"; exit 1
fi
systemd-run --quiet --unit dk1836-personal --uid dk1836sign --gid dk1836sign \
    agentctl attest-serve "$base/personal-service.json"
runuser -u dk1836sign -- agentctl attest-init "$base/personal-service.json" | cmp - "$base/personal-signer"
runuser -u dkclient1 -- agentctl -C /home/dkclient1/personal-next attest-status --probe
echo 'Second revisions, revocation and restart passed'

git clone -q --mirror "$base/personal.git" "$base/automatic.git"
git config --file "$base/mirror.gitconfig" --add safe.directory "$base/automatic.git"
runuser -u dkclient1 -- env GIT_CONFIG_GLOBAL="$base/mirror.gitconfig" git clone -q -b rx-941 "$base/automatic.git" /home/dkclient1/automatic
cat > "$base/automatic-install.json" <<'JSON'
{"origin":"/srv/dk1836-stand/automatic.git","source":"/srv/dk1836-stand/automatic.git","standards":"/srv/dk1836-stand/rules","task_prefix":"RX","user":"dkclient1","checkout":"/home/dkclient1/automatic"}
JSON
agentctl attest-setup-local "$base/automatic-install.json"
agentctl attest-setup-local "$base/automatic-install.json"
runuser -u dkclient1 -- agentctl -C /home/dkclient1/automatic attest RX-941
service_suffix=$(printf '%s' "$base/automatic.git" | sha256sum | cut -c1-16)
systemctl stop "devkit-rt-$service_suffix.service"
test "$(systemctl is-enabled "devkit-rt-$service_suffix.socket")" = enabled
systemctl is-active --quiet "devkit-rt-$service_suffix.socket"
test "$(systemctl show --property=ActiveState --value "devkit-rt-$service_suffix.service")" = inactive
test "$(systemctl show --property=LoadState --value "devkit-rt-$service_suffix.service")" = loaded
runuser -u dkclient1 -- agentctl -C /home/dkclient1/automatic attest-status --probe --active-only
echo 'Automatic local install, task and restart passed'

runuser -u dkclient1 -- python3 - "/home/dkclient1/automatic/$audit" <<'PY'
import json
from pathlib import Path
import re
import sys

p = Path(sys.argv[1])
r = json.loads(p.read_text())
r['architecture'] = dict(result='checked', goal='Наблюдать запись и возврат с контролем.',
    decision='Выделить простые функции записи и чтения.', boundaries='Пакет тестового проекта.',
    alternative='Один общий вызов.', justification='Отдельные точки можно проверить.',
    evidence=['packet.go:5 условный setter и packet.go:11 getter.'])
for rule in r['rules']:
    rule['result'] = 'checked'
    for f in rule.get('files', []):
        if not f.get('objects'):
            f['reason'] = 'В тестовом строковом пакете нет объектов этого правила.'
    if not rule['id'].endswith(':STYLE-001'):
        rule['applicability'] = 'not_applicable'
        rule['reason'] = 'В синтетическом пакете есть только строковые функции и их проверяемые вызовы.'
        continue
    rule['applicability'] = 'applicable'
    rule['reason'] = 'Имена функций проверяются по наблюдениям и коду.'
    done = {(e['object'], e['check']) for e in rule['evidence']}
    for t in rule['targets']:
        e = dict(object=t['object'], location=t['location'], observation='Объявление и тело функции проверены.')
        words = re.findall(r'[A-Z]?[a-z]+', t['symbol'])
        rule['evidence'].append(dict(**e, check='meaning', result='checked', symbol=t['symbol'],
            word_checks=[dict(word=word, meaning=word, fact='Часть объявленного имени.',
                              location=t['location'], result='checked') for word in words]))
        for check in ('writes','result'):
            if (t['object'], check) not in done:
                rule['evidence'].append(dict(**e, check=check, result='not_applicable'))
p.write_text(json.dumps(r, ensure_ascii=False))
PY
runuser -u dkclient1 -- bash -euo pipefail -s <<'MERGE'
cd "$HOME/automatic"
export GIT_CONFIG_GLOBAL=/srv/dk1836-stand/mirror.gitconfig
audit=docs/tasks/RX-941.review-audit.json
git config user.name 'Synthetic reviewer'
git config user.email fixture@example.invalid
git branch main origin/main
git add "$audit"
git commit -qm 'RX-941 completed synthetic review'
taskctl review audit-check RX-941
taskctl review level RX-941 2 "Стенд: проверены обе подписанные цели"
git add docs/tasks/RX-941.md
git commit -qm 'RX-941 record synthetic review level'
taskctl review clean RX-941 "Стенд: проверка потребителя результата и условной записи"
git add docs/tasks/RX-941.md
if ! git diff --cached --quiet; then
    git commit -qm 'RX-941 record synthetic review'
fi
taskctl rehearse RX-941
git add docs/tasks/RX-941.md
git commit -qm 'RX-941 record test rehearsal'
before=$(git rev-parse main)
python3 - "$audit" <<'PY'
import json
from pathlib import Path
import sys
path = Path(sys.argv[1])
report = json.loads(path.read_text())
rule = next(it for it in report["rules"] if it["id"].endswith(":STYLE-001"))
entry = next(it for it in rule["evidence"] if it.get("object_comparison", {}).get("proof", {}).get("runtime"))
entry["object_comparison"]["proof"]["runtime"]["payload"] += " "
path.write_text(json.dumps(report, ensure_ascii=False))
PY
git add "$audit"
git commit -qm 'RX-941 tamper fixture receipt'
log=$(mktemp)
if shipctl merge RX-941 --test 'GO111MODULE=off go test' --train >"$log" 2>&1; then
    echo 'Tampered receipt was accepted' >&2
    exit 1
fi
grep 'подпись не подтверждена' "$log" || { cat "$log" >&2; exit 1; }
test "$(git rev-parse main)" = "$before"
git revert --no-edit HEAD
taskctl rehearse RX-941
git add docs/tasks/RX-941.md
git commit -qm 'RX-941 record final test rehearsal'
shipctl merge RX-941 --test 'GO111MODULE=off go test' --train
test "$(git rev-parse main)" != "$before"
MERGE
